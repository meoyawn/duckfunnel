package warehouse

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/meoyawn/duckfunnel/internal/domain"
)

// PageRow is one page of the funnel's first step: the people who viewed it in the range, how many of them went on
// through each later step after viewing it, and who of them paid after viewing it, in the range, and how much.
type PageRow struct {
	Path string `json:"path"`
	// Small is a row ranked by a rate with too few people at the first step to rank with the rest.
	Small   bool    `json:"small,omitempty"`
	People  []int64 `json:"people"`
	Paying  int64   `json:"paying"`
	Revenue []Money `json:"revenue"`
}

func (p *PageRow) measured() measured { return measured{p.People, p.Paying, p.Revenue} }

// pagesQuery is what both parts of Pages read: the funnel from every page viewed, and what was paid after each.
func pagesQuery(funnel domain.Funnel, r Range) (string, []any) {
	with, args := stepsFrom(funnel, r, true)
	with += `, paid AS (
		SELECT v.page, v.person, e.currency, sum(e.amount)::BIGINT AS amount
		FROM s0 AS v JOIN activity AS e ON e.person = v.person
		WHERE e.amount IS NOT NULL AND e."time" >= v.entered AND e."time" < ?
		GROUP BY v.page, v.person, e.currency
	), payers AS (SELECT page, person, bool_or(amount > 0) AS paying FROM paid GROUP BY page, person)`
	return with, append(args, r.end())
}

// Pages counts every page of the funnel's first step people viewed in the range, not only the first they came to:
// a person counts on each, so the rows overlap and do not add up. Each later step is one reached after viewing the
// page, in the funnel's order and window; paying and revenue are what was paid after viewing it, in the range,
// refunds taken off.
func (w *Warehouse) Pages(ctx context.Context, funnel domain.Funnel, order Order, r Range) ([]PageRow, Order, error) {
	with, args := pagesQuery(funnel, r)
	columns, joins := make([]string, len(funnel.Steps)), []string{}
	for i := range funnel.Steps {
		columns[i] = fmt.Sprintf("count(s%d.person)", i)
		if i > 0 {
			joins = append(joins, fmt.Sprintf("LEFT JOIN s%d ON s%d.person = s0.person AND s%d.page = s0.page", i, i, i))
		}
	}
	// Pages viewed before paying come first, so a long tail of pages never pushes the money out.
	found, err := collect(ctx, w.db, with+`
		SELECT s0.page, `+strings.Join(columns, ", ")+`, count_if(coalesce(payers.paying, false))
		FROM s0 `+strings.Join(joins, " ")+` LEFT JOIN payers ON payers.person = s0.person AND payers.page = s0.page
		GROUP BY s0.page ORDER BY bool_or(payers.person IS NOT NULL) DESC, 2 DESC, s0.page LIMIT ?`,
		append(slices.Clip(args), maxRows), func(rows *sql.Rows, each *PageRow) error {
			each.People, each.Revenue = make([]int64, len(funnel.Steps)), []Money{}
			return rows.Scan(append(append([]any{&each.Path}, pointers(each.People)...), &each.Paying)...)
		})
	if err != nil {
		return nil, order, fmt.Errorf("pages: %w", err)
	}
	if err := w.addPageRevenue(ctx, with, args, found); err != nil {
		return nil, order, err
	}
	order = order.or(slices.ContainsFunc(found, func(each PageRow) bool { return len(each.Revenue) > 0 }))
	rankPages(found, order)
	return found, order, nil
}

// addPageRevenue gives each page what its viewers paid after viewing it.
func (w *Warehouse) addPageRevenue(ctx context.Context, with string, args []any, into []PageRow) error {
	type paid struct {
		page  string
		money Money
	}
	found, err := collect(ctx, w.db, with+`
		SELECT page, currency, sum(amount)::BIGINT FROM paid GROUP BY page, currency ORDER BY 3 DESC, 2`, args,
		func(rows *sql.Rows, each *paid) error {
			return rows.Scan(&each.page, &each.money.Currency, &each.money.Amount)
		})
	if err != nil {
		return fmt.Errorf("pages revenue: %w", err)
	}
	at := map[string]*PageRow{}
	for i := range into {
		at[into[i].Path] = &into[i]
	}
	for _, each := range found {
		if row, ok := at[each.page]; ok {
			row.Revenue = append(row.Revenue, each.money)
		}
	}
	return nil
}

// rankPages puts the most first, and marks what a rate ranks too few people of.
func rankPages(rows []PageRow, order Order) {
	all := make([]measured, len(rows))
	for i := range rows {
		all[i] = rows[i].measured()
	}
	r := newRanking(order, all)
	for i := range rows {
		rows[i].Small = r.small(rows[i].measured())
	}
	slices.SortStableFunc(rows, func(a, b PageRow) int {
		return cmp.Or(r.compare(a.measured(), b.measured()), strings.Compare(a.Path, b.Path))
	})
}
