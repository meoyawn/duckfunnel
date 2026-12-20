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

// PageRow is one page of the funnel's first step: the people who viewed it in the range and how many of them went on
// through each later step after viewing it, and the payers the credit gives a share of what they paid in the range.
type PageRow struct {
	Path string `json:"path"`
	// NoPage is the row of the payers who viewed no page before they first paid: always the last.
	NoPage bool `json:"noPage,omitempty"`
	// Small is a row ranked by a rate with too few people at the first step to rank with the rest.
	Small   bool    `json:"small,omitempty"`
	People  []int64 `json:"people"`
	Paying  int64   `json:"paying"`
	Revenue []Money `json:"revenue"`
}

func (p *PageRow) measured() measured { return measured{p.People, p.Paying, p.Revenue} }

// Credit is which of the pages a payer viewed before they first paid get what they paid: every one an even share
// (split), or the last or the first of them all of it. Whichever it is, the rows' revenue adds up to the range's.
type Credit struct{ value string }

const (
	creditSplit = "split"
	creditLast  = "last"
	creditFirst = "first"
)

// NewCredit parses a submitted credit: split (none is split), last or first.
func NewCredit(value string) (Credit, error) {
	switch value {
	case "", creditSplit:
		return Credit{creditSplit}, nil
	case creditLast, creditFirst:
		return Credit{value}, nil
	default:
		return Credit{}, fmt.Errorf("credit %q is not one of split, last, first", value)
	}
}

func (c Credit) String() string { return cmp.Or(c.value, creditSplit) }

// credited is the pages each payer's money goes to, as the k-th of n shares.
func (c Credit) credited() string {
	switch c.value {
	case creditLast:
		return `SELECT person, arg_max(page, (last_at, page)) AS page, 1 AS k, 1 AS n FROM seen GROUP BY person`
	case creditFirst:
		return `SELECT person, arg_min(page, (first_at, page)) AS page, 1 AS k, 1 AS n FROM seen GROUP BY person`
	default:
		return `SELECT person, page, row_number() OVER (PARTITION BY person ORDER BY page) AS k,
		  count(*) OVER (PARTITION BY person) AS n FROM seen`
	}
}

// pagesQuery is what every part of Pages reads: the funnel from every page viewed, and each payer's money in shares.
//
// A payer is whoever paid in the range, with what they paid in it, refunds taken off, as Attribution has them. Their
// pages are the first step's pages they viewed before their first payment, whenever that was, so a renewal goes to the
// pages that brought the sale. Of n shares the k-th is amount·k/n less amount·(k-1)/n, rounded down: the shares
// differ by a cent at most and add up to the amount exactly. Whoever viewed no page before paying is a share of their
// own, its page NULL.
func pagesQuery(funnel domain.Funnel, credit Credit, r Range) (string, []any) {
	with, args := stepsFrom(funnel, r, true)
	viewed, viewedArgs := stepCondition(funnel.Steps[0])
	with += `, paid AS (
		SELECT person, currency, sum(amount)::BIGINT AS amount FROM activity
		WHERE amount IS NOT NULL AND "time" >= ? AND "time" < ? GROUP BY person, currency
	), converted AS (
		SELECT person, min("time") AS at FROM activity
		WHERE amount IS NOT NULL AND person IN (SELECT person FROM paid) GROUP BY person
	), seen AS (
		SELECT e.person, e.path AS page, min(e."time") AS first_at, max(e."time") AS last_at
		FROM activity AS e JOIN converted AS c ON c.person = e.person
		WHERE ` + viewed + ` AND e.path IS NOT NULL AND e."time" < c.at GROUP BY e.person, e.path
	), credited AS (` + credit.credited() + `
		UNION ALL SELECT person, NULL, 1, 1 FROM converted WHERE person NOT IN (SELECT person FROM seen)
	), shares AS (
		SELECT c.page, c.person, p.currency, p.amount > 0 AS paying,
		  (p.amount * c.k // c.n - p.amount * (c.k - 1) // c.n)::BIGINT AS amount
		FROM credited AS c JOIN paid AS p ON p.person = c.person
	)`
	args = append(args, r.From, r.end())
	return with, append(args, viewedArgs...)
}

// stepJoins joins each later step to the first by person and page, and counts the people at each step as pN.
func stepJoins(steps int, distinct string) (counts, joins string) {
	columns, joined := make([]string, steps), []string{}
	for i := range steps {
		columns[i] = fmt.Sprintf("count(%ss%d.person) AS p%d", distinct, i, i)
		if i > 0 {
			joined = append(joined, fmt.Sprintf("LEFT JOIN s%d ON s%d.person = s0.person AND s%d.page = s0.page", i, i, i))
		}
	}
	return strings.Join(columns, ", "), strings.Join(joined, " ")
}

// Pages counts every page of the funnel's first step people viewed in the range, not only the first they came to:
// a person counts on each, so the people overlap and do not add up. Each later step is one reached after viewing the
// page, within the funnel's window and in its order, unless it has none. Paying and revenue are the credit's: the
// range's payers, by the pages they viewed before they first paid, so the revenue adds up to the range's; payers who
// viewed none are one row, always last. All is everyone: the people who viewed any page, and every payer.
func (w *Warehouse) Pages(
	ctx context.Context, funnel domain.Funnel, credit Credit, order Order, r Range,
) ([]PageRow, PageRow, Order, error) {
	with, args := pagesQuery(funnel, credit, r)
	steps := len(funnel.Steps)
	counts, joins := stepJoins(steps, "")
	zeros := make([]string, steps)
	for i := range steps {
		zeros[i] = fmt.Sprintf("coalesce(counted.p%d, 0)", i)
	}
	// Pages that get money come first, so a long tail of pages never pushes the money out.
	found, err := collect(ctx, w.db, with+`
		SELECT pages.page, `+strings.Join(zeros, ", ")+`, coalesce(pay.paying, 0)
		FROM (SELECT page FROM s0 UNION SELECT page FROM shares) AS pages
		LEFT JOIN (SELECT s0.page, `+counts+` FROM s0 `+joins+` GROUP BY s0.page) AS counted
		  ON counted.page = pages.page
		LEFT JOIN (SELECT page, count(DISTINCT person) FILTER (WHERE paying) AS paying FROM shares GROUP BY page) AS pay
		  ON pay.page IS NOT DISTINCT FROM pages.page
		ORDER BY pay.paying IS NOT NULL DESC, 2 DESC, pages.page NULLS LAST LIMIT ?`,
		append(slices.Clip(args), maxRows), func(rows *sql.Rows, each *PageRow) error {
			var page sql.NullString
			each.People, each.Revenue = make([]int64, steps), []Money{}
			err := rows.Scan(append(append([]any{&page}, pointers(each.People)...), &each.Paying)...)
			each.Path, each.NoPage = page.String, !page.Valid
			return err
		})
	if err != nil {
		return nil, PageRow{}, order, fmt.Errorf("pages: %w", err)
	}
	all, err := w.allPages(ctx, with, args, steps)
	if err != nil {
		return nil, all, order, err
	}
	if err := w.addPageRevenue(ctx, with, args, found); err != nil {
		return nil, all, order, err
	}
	order = order.or(len(all.Revenue) > 0)
	rankPages(found, order)
	return found, all, order, nil
}

// allPages is everyone the rows count, each once: the people who viewed any page and went on, and every payer.
func (w *Warehouse) allPages(ctx context.Context, with string, args []any, steps int) (PageRow, error) {
	all := PageRow{People: make([]int64, steps), Revenue: []Money{}}
	counts, joins := stepJoins(steps, "DISTINCT ")
	row := w.db.QueryRowContext(ctx, with+`
		SELECT `+counts+`, (SELECT count(DISTINCT person) FROM paid WHERE amount > 0) FROM s0 `+joins, args...)
	if err := row.Scan(append(pointers(all.People), &all.Paying)...); err != nil {
		return all, fmt.Errorf("pages in all: %w", err)
	}
	revenue, err := collect(ctx, w.db, with+`
		SELECT currency, sum(amount)::BIGINT FROM shares GROUP BY currency ORDER BY 2 DESC, 1`, args,
		func(rows *sql.Rows, each *Money) error { return rows.Scan(&each.Currency, &each.Amount) })
	if err != nil {
		return all, fmt.Errorf("pages revenue in all: %w", err)
	}
	all.Revenue = revenue
	return all, nil
}

// addPageRevenue gives each page its shares of what was paid.
func (w *Warehouse) addPageRevenue(ctx context.Context, with string, args []any, into []PageRow) error {
	type paid struct {
		page  sql.NullString
		money Money
	}
	found, err := collect(ctx, w.db, with+`
		SELECT page, currency, sum(amount)::BIGINT FROM shares GROUP BY page, currency ORDER BY 3 DESC, 2`, args,
		func(rows *sql.Rows, each *paid) error {
			return rows.Scan(&each.page, &each.money.Currency, &each.money.Amount)
		})
	if err != nil {
		return fmt.Errorf("pages revenue: %w", err)
	}
	type key struct {
		path   string
		noPage bool
	}
	at := map[key]*PageRow{}
	for i := range into {
		at[key{into[i].Path, into[i].NoPage}] = &into[i]
	}
	for _, each := range found {
		if row, ok := at[key{each.page.String, !each.page.Valid}]; ok {
			row.Revenue = append(row.Revenue, each.money)
		}
	}
	return nil
}

// rankPages puts the most first and the payers who viewed no page last, and marks what a rate ranks too few people of.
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
		return cmp.Or(later(a.NoPage, b.NoPage), r.compare(a.measured(), b.measured()), strings.Compare(a.Path, b.Path))
	})
}
