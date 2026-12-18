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

// AttributionRow is one origin: how far its people got, who of them paid in the range and how much, and the links
// they came by.
type AttributionRow struct {
	Origin string `json:"origin"`
	// Unknown is the row of the people no first visit is on record for: whatever brought them, nobody saw it.
	Unknown bool `json:"unknown,omitempty"`
	// Channel is the kind of place most of a source's people came from.
	Channel string            `json:"channel,omitempty"`
	People  []int64           `json:"people"`
	Paying  int64             `json:"paying"`
	Revenue []Money           `json:"revenue"`
	Links   []AttributionLink `json:"links"`
}

// AttributionLink is one way people first came: the site the link was on, and the labels it carried.
type AttributionLink struct {
	Touch

	People  []int64 `json:"people"`
	Paying  int64   `json:"paying"`
	Revenue []Money `json:"revenue"`
}

// linkColumns are what tells one link from another, in the order fields lists them.
const linkColumns = "channel, referrer, source, medium, campaign, term, content"

func (t *Touch) fields() []any {
	return []any{&t.Channel, &t.Referrer, &t.Source, &t.Medium, &t.Campaign, &t.Term, &t.Content}
}

// AttributionSort is what attribution ranks its origins, and the links of each, by: the most first.
type AttributionSort struct{ value string }

const (
	sortPeople  = "people"
	sortPaying  = "paying"
	sortRevenue = "revenue"
)

// NewAttributionSortFromValue parses a submitted sort; none is revenue when the range has any, else people.
func NewAttributionSortFromValue(value string) (AttributionSort, error) {
	switch value {
	case "", sortPeople, sortPaying, sortRevenue:
		return AttributionSort{value}, nil
	default:
		return AttributionSort{}, fmt.Errorf("sort %q is not one of people, paying, revenue", value)
	}
}

func (s AttributionSort) String() string { return s.value }

// or is the sort asked for, else revenue when some row has any, else people.
func (s AttributionSort) or(rows []AttributionRow) AttributionSort {
	switch {
	case s.value != "":
		return s
	case slices.ContainsFunc(rows, func(each AttributionRow) bool { return len(each.Revenue) > 0 }):
		return AttributionSort{sortRevenue}
	default:
		return AttributionSort{sortPeople}
	}
}

// origin tells rows apart: people no first visit is on record for are a row of their own.
type origin struct {
	value   string
	unknown bool
}

// attributionQuery is what every part of attribution reads: everyone who entered the funnel in the range or paid in
// it, as came, with where they first came from, and the counts and joins that tell how far each got.
type attributionQuery struct {
	with         string
	args         []any
	counts, from string
	steps        int
}

func newAttributionQuery(funnel domain.Funnel, by Breakdown, r Range) attributionQuery {
	with, args := funnelSteps(funnel, r)
	unknown := "false"
	if by.touches() {
		unknown = "p.touched IS NULL"
	}
	// A labeled link in an email is the same link whichever mail app it was opened in, and a link's tag that names
	// the site it was on says all that the site's referrer would.
	with += `, i AS (` + by.firsts() + `), paid AS (
		SELECT person, currency, sum(amount)::BIGINT AS amount FROM activity
		WHERE amount IS NOT NULL AND "time" >= ? AND "time" < ? GROUP BY person, currency
	), came AS (
		SELECT x.person, coalesce(` + by.column() + `, '') AS origin, ` + unknown + ` AS unknown,
		  coalesce(p.channel, '') AS channel,
		  CASE WHEN (p.channel = 'email' AND p.utm_source IS NOT NULL) OR p.referrer = p.utm_source THEN ''
		    ELSE coalesce(p.referrer, '') END AS referrer,
		  coalesce(p.utm_source, '') AS source, coalesce(p.utm_medium, '') AS medium,
		  coalesce(p.utm_campaign, '') AS campaign, coalesce(p.utm_term, '') AS term,
		  coalesce(p.utm_content, '') AS content,
		  x.person IN (SELECT person FROM paid) AS pays,
		  x.person IN (SELECT person FROM paid WHERE amount > 0) AS paying
		FROM (SELECT person FROM s0 UNION SELECT person FROM paid) AS x
		LEFT JOIN people AS p ON p.id = x.person LEFT JOIN i ON i.person = x.person)`
	columns, joins := make([]string, len(funnel.Steps)), make([]string, len(funnel.Steps))
	for i := range funnel.Steps {
		columns[i] = fmt.Sprintf("count(s%d.person)", i)
		joins[i] = fmt.Sprintf("LEFT JOIN s%d ON s%d.person = came.person", i, i)
	}
	return attributionQuery{
		with: with, args: append(args, r.From, r.end()), steps: len(funnel.Steps),
		counts: strings.Join(columns, ", ") + ", count_if(paying)", from: " FROM came " + strings.Join(joins, " "),
	}
}

// Attribution splits a funnel by where its people first came from, and each origin by link.
//
// Paying and revenue are the range's: whoever paid in it, entered or not, with what they paid in it, refunds taken
// off. So the rows' revenue adds up to the range's.
func (w *Warehouse) Attribution(
	ctx context.Context, funnel domain.Funnel, by Breakdown, sort AttributionSort, r Range,
) ([]AttributionRow, AttributionSort, error) {
	q := newAttributionQuery(funnel, by, r)
	// Whoever paid comes first, so a long tail of origins never pushes their money out.
	found, err := collect(ctx, w.db, q.with+`
		SELECT origin, unknown, `+q.counts+q.from+` GROUP BY origin, unknown
		ORDER BY bool_or(pays) DESC, 3 DESC, origin, unknown LIMIT ?`,
		append(slices.Clip(q.args), maxRows), func(rows *sql.Rows, each *AttributionRow) error {
			each.People, each.Revenue, each.Links = make([]int64, q.steps), []Money{}, []AttributionLink{}
			into := append([]any{&each.Origin, &each.Unknown}, pointers(each.People)...)
			return rows.Scan(append(into, &each.Paying)...)
		})
	if err != nil {
		return nil, sort, fmt.Errorf("attribution: %w", err)
	}
	at := map[origin]*AttributionRow{}
	for i := range found {
		at[origin{found[i].Origin, found[i].Unknown}] = &found[i]
	}
	if err := w.addLinks(ctx, q, at); err != nil {
		return nil, sort, err
	}
	if by.value == bySource {
		if err := w.addChannels(ctx, q, at); err != nil {
			return nil, sort, err
		}
	}
	if err := w.addRevenue(ctx, q, at); err != nil {
		return nil, sort, err
	}
	sort = sort.or(found)
	rank(found, sort)
	return found, sort, nil
}

// addLinks gives each origin the links that brought the most people, and every one that brought money.
func (w *Warehouse) addLinks(ctx context.Context, q attributionQuery, into map[origin]*AttributionRow) error {
	type row struct {
		origin origin
		link   AttributionLink
	}
	links, err := collect(ctx, w.db, q.with+`
		SELECT origin, unknown, `+linkColumns+`, `+q.counts+q.from+` GROUP BY origin, unknown, `+linkColumns+`
		QUALIFY row_number() OVER (PARTITION BY origin, unknown
		  ORDER BY bool_or(pays) DESC, count(s0.person) DESC, `+linkColumns+`) <= ?
		ORDER BY count(s0.person) DESC, `+linkColumns,
		append(slices.Clip(q.args), maxLinks), func(rows *sql.Rows, each *row) error {
			each.link.People, each.link.Revenue = make([]int64, q.steps), []Money{}
			into := append([]any{&each.origin.value, &each.origin.unknown}, each.link.fields()...)
			into = append(into, pointers(each.link.People)...)
			return rows.Scan(append(into, &each.link.Paying)...)
		})
	if err != nil {
		return fmt.Errorf("attribution links: %w", err)
	}
	for _, each := range links {
		if row, ok := into[each.origin]; ok {
			row.Links = append(row.Links, each.link)
		}
	}
	return nil
}

func pointers(values []int64) []any {
	all := make([]any, len(values))
	for i := range values {
		all[i] = &values[i]
	}
	return all
}

// addChannels gives each source the kind of place most of its people came from.
func (w *Warehouse) addChannels(ctx context.Context, q attributionQuery, into map[origin]*AttributionRow) error {
	type most struct {
		origin  origin
		channel string
	}
	found, err := collect(ctx, w.db, q.with+`
		SELECT origin, unknown, channel FROM came WHERE channel <> '' GROUP BY origin, unknown, channel
		QUALIFY row_number() OVER (PARTITION BY origin, unknown ORDER BY count(*) DESC, channel) = 1`, q.args,
		func(rows *sql.Rows, each *most) error {
			return rows.Scan(&each.origin.value, &each.origin.unknown, &each.channel)
		})
	if err != nil {
		return fmt.Errorf("attribution channels: %w", err)
	}
	for _, each := range found {
		if row, ok := into[each.origin]; ok {
			row.Channel = each.channel
		}
	}
	return nil
}

// addRevenue gives each origin, and each of its links, what their people paid in the range.
func (w *Warehouse) addRevenue(ctx context.Context, q attributionQuery, into map[origin]*AttributionRow) error {
	type paid struct {
		origin origin
		whole  bool
		touch  Touch
		money  Money
	}
	found, err := collect(ctx, w.db, q.with+`
		SELECT origin, unknown, grouping(channel) = 1, coalesce(channel, ''), coalesce(referrer, ''),
		  coalesce(source, ''), coalesce(medium, ''), coalesce(campaign, ''), coalesce(term, ''), coalesce(content, ''),
		  currency, sum(amount)::BIGINT
		FROM (SELECT came.*, paid.currency, paid.amount FROM came JOIN paid ON paid.person = came.person)
		GROUP BY GROUPING SETS ((origin, unknown, currency), (origin, unknown, `+linkColumns+`, currency))
		ORDER BY 12 DESC, 11`, q.args,
		func(rows *sql.Rows, each *paid) error {
			fields := append([]any{&each.origin.value, &each.origin.unknown, &each.whole}, each.touch.fields()...)
			return rows.Scan(append(fields, &each.money.Currency, &each.money.Amount)...)
		})
	if err != nil {
		return fmt.Errorf("attribution revenue: %w", err)
	}
	for _, each := range found {
		row, ok := into[each.origin]
		if !ok {
			continue
		}
		if each.whole {
			row.Revenue = append(row.Revenue, each.money)
			continue
		}
		for i := range row.Links {
			if link := &row.Links[i]; link.Touch == each.touch {
				link.Revenue = append(link.Revenue, each.money)
			}
		}
	}
	return nil
}

// ranking compares rows, or links, by what is asked, then by people, then by revenue. Money in another currency than
// the one most was paid in counts only to break ties.
type ranking struct {
	by   string
	main string
}

func newRanking(rows []AttributionRow, by AttributionSort) ranking {
	totals := map[string]int64{}
	for _, row := range rows {
		for _, money := range row.Revenue {
			totals[money.Currency] += money.Amount
		}
	}
	most := ranking{by: by.value}
	for currency, amount := range totals {
		if most.main == "" || amount > totals[most.main] || (amount == totals[most.main] && currency < most.main) {
			most.main = currency
		}
	}
	return most
}

func (r ranking) amount(revenue []Money) int64 {
	for _, money := range revenue {
		if money.Currency == r.main {
			return money.Amount
		}
	}
	return 0
}

// compare is below zero when a comes first.
func (r ranking) compare(aPeople, bPeople []int64, aPaying, bPaying int64, aRevenue, bRevenue []Money) int {
	people, revenue := cmp.Compare(bPeople[0], aPeople[0]), cmp.Compare(r.amount(bRevenue), r.amount(aRevenue))
	switch r.by {
	case sortPaying:
		return cmp.Or(cmp.Compare(bPaying, aPaying), revenue, people)
	case sortRevenue:
		return cmp.Or(revenue, people)
	default:
		return cmp.Or(people, revenue)
	}
}

// rank puts the most first, and the unknown last.
func rank(rows []AttributionRow, by AttributionSort) {
	r := newRanking(rows, by)
	slices.SortStableFunc(rows, func(a, b AttributionRow) int {
		if a.Unknown != b.Unknown {
			if a.Unknown {
				return 1
			}
			return -1
		}
		return cmp.Or(r.compare(a.People, b.People, a.Paying, b.Paying, a.Revenue, b.Revenue),
			strings.Compare(a.Origin, b.Origin))
	})
	for i := range rows {
		// The database gave the links by people, then by what they say, which breaks the remaining ties.
		slices.SortStableFunc(rows[i].Links, func(a, b AttributionLink) int {
			return r.compare(a.People, b.People, a.Paying, b.Paying, a.Revenue, b.Revenue)
		})
	}
}
