package warehouse

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
)

// Order is how a table of a funnel ranks its rows, the most first: by the people at a step, by the share of the first
// step's people who reached one, by who paid, or by what they paid. A rate from a few people says little, so ranked
// by a rate, rows with fewer people at the first step than the order's least go below the rest, marked small.
type Order struct {
	by    string
	step  int
	least int64
}

const (
	sortPeople  = "people"
	sortPaying  = "paying"
	sortRevenue = "revenue"
	sortStep    = "step"
	sortRate    = "rate"
	// DefaultMinVisitors is the fewest people at the first step a rate ranks with the rest, unless asked.
	DefaultMinVisitors = 20
)

// NewOrder parses a submitted sort: people (at the first step), paying, revenue, stepN (people at step N, the first
// being 0) or rateN (the first step's share that reached step N). None is revenue when the range has any, else people.
func NewOrder(value string, minVisitors int64) (Order, error) {
	if minVisitors < 0 {
		return Order{}, fmt.Errorf("min_visitors %d is below 0", minVisitors)
	}
	switch value {
	case "", sortPeople, sortPaying, sortRevenue:
		return Order{by: value, least: minVisitors}, nil
	}
	for _, kind := range []string{sortStep, sortRate} {
		digits, ok := strings.CutPrefix(value, kind)
		if step, err := strconv.Atoi(digits); ok && err == nil && step >= 1 && digits == strconv.Itoa(step) {
			return Order{by: kind, step: step, least: minVisitors}, nil
		}
	}
	return Order{}, fmt.Errorf("sort %q is not one of people, paying, revenue, stepN, rateN", value)
}

// Fits says whether a funnel has the step the order ranks by.
func (o Order) Fits(steps int) error {
	if o.step >= steps {
		return fmt.Errorf("sort %q needs step %d, and the funnel's last is %d", o, o.step, steps-1)
	}
	return nil
}

func (o Order) String() string {
	if o.step > 0 {
		return o.by + strconv.Itoa(o.step)
	}
	return o.by
}

// MinVisitors is the fewest people at the first step a rate ranks with the rest.
func (o Order) MinVisitors() int64 { return o.least }

// or is the order asked for, else revenue when there is some, else people.
func (o Order) or(revenue bool) Order {
	switch {
	case o.by != "":
		return o
	case revenue:
		return Order{by: sortRevenue, least: o.least}
	default:
		return Order{by: sortPeople, least: o.least}
	}
}

// measured is what a row is ranked by: the people at each step, who paid and what.
type measured struct {
	people  []int64
	paying  int64
	revenue []Money
}

// ranking compares rows by what is asked, then by people, then by revenue. Money in another currency than the one
// most was paid in counts only to break ties.
type ranking struct {
	order Order
	main  string
}

func newRanking(order Order, rows []measured) ranking {
	totals := map[string]int64{}
	for _, row := range rows {
		for _, money := range row.revenue {
			totals[money.Currency] += money.Amount
		}
	}
	most := ranking{order: order}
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

// small is whether a row's rates come from too few people to rank with the rest.
func (r ranking) small(row measured) bool {
	return r.order.by == sortRate && row.people[0] < r.order.least
}

// compare is below zero when a comes first.
func (r ranking) compare(a, b measured) int {
	people, revenue := cmp.Compare(b.people[0], a.people[0]), cmp.Compare(r.amount(b.revenue), r.amount(a.revenue))
	switch r.order.by {
	case sortPaying:
		return cmp.Or(cmp.Compare(b.paying, a.paying), revenue, people)
	case sortRevenue:
		return cmp.Or(revenue, people)
	case sortStep:
		return cmp.Or(cmp.Compare(b.people[r.order.step], a.people[r.order.step]), revenue, people)
	case sortRate:
		return cmp.Or(later(r.small(a), r.small(b)), r.rates(a, b), people, revenue)
	default:
		return cmp.Or(people, revenue)
	}
}

// rates is below zero when a's rate is the higher; nobody at the first step is the lowest rate of all.
func (r ranking) rates(a, b measured) int {
	if a.people[0] == 0 || b.people[0] == 0 {
		return later(a.people[0] == 0, b.people[0] == 0)
	}
	step := r.order.step
	return cmp.Compare(b.people[step]*a.people[0], a.people[step]*b.people[0])
}

// later is above zero when only a is so, and so goes after b.
func later(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}
