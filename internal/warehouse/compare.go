package warehouse

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

const (
	// maxTested is how many groups, the largest first, are tested against each other.
	maxTested = 10
	// chance is how likely chance alone may be to make a difference that is still called real.
	chance = 0.05
)

// Comparison asks what people did after an event, by a property of that event.
type Comparison struct {
	// Start is the event each person is counted from: their first in the range that has Where's properties.
	Start string
	Where map[string]string
	// By is the property of the start event that groups people; everyone is one group when it is empty.
	By    string
	Goals []string
	// Days is how long after their start event a person has to reach a goal.
	Days int
}

// Outcome is what some of a group's people did within the window.
type Outcome struct {
	People int64     `json:"people"`
	Goals  []Reached `json:"goals"`
	// Revenue is what they paid from their start event to the end of the window, refunds taken off.
	Revenue []Money `json:"revenue"`
}

// Reached is how many people reached a goal.
type Reached struct {
	Goal   string `json:"goal"`
	People int64  `json:"people"`
	// Rate is the share who did, only of people whose window is over: the rest may still.
	Rate *float64 `json:"rate,omitempty"`
}

// Group is the people whose start event had one value of the property.
type Group struct {
	Group string `json:"group"`
	// NoValue is the group whose start event did not have the property.
	NoValue bool `json:"noValue,omitempty"`
	// Finished are the people whose window is over, and Unfinished those who still have time.
	Finished   Outcome `json:"finished"`
	Unfinished Outcome `json:"unfinished"`
}

func (g *Group) name() string {
	if g.NoValue {
		return "(no value)"
	}
	return fmt.Sprintf("%q", g.Group)
}

// Verdict says whether a goal's rates mean anything, for this many people.
type Verdict struct {
	Goal string `json:"goal"`
	// Differs is whether any two groups differ by more than chance would make them.
	Differs bool   `json:"differs"`
	Says    string `json:"says"`
}

// property reads one of an event's properties as text. The path is a placeholder.
const property = `json_extract_string(properties, ?)`

func propertyPath(name string) string { return "$." + name }

// Compare counts what people did after their first start event in the range, in groups, the largest first.
//
// It counts from the start event, so groups that were treated at different times have had the same time to reach a
// goal. The start event is no goal of its own, but what it paid is revenue.
func (w *Warehouse) Compare(ctx context.Context, asked Comparison, r Range, now time.Time) ([]Group, error) {
	by, args := "NULL::VARCHAR", []any{}
	if asked.By != "" {
		by, args = property, append(args, propertyPath(asked.By))
	}
	args = append(args, asked.Days, asked.Start, r.From, r.end())
	for name, value := range asked.Where {
		args = append(args, propertyPath(name), value)
	}
	where := strings.Repeat(" AND "+property+" = ?", len(asked.Where))
	goals, goalArgs := in(asked.Goals)
	args = append(append(args, now, now), goalArgs...)
	args = append(args, now)
	type row struct {
		group      sql.NullString
		finished   bool
		kind, what string
		count      int64
	}
	rows, err := collect(ctx, w.db, `
		WITH starts AS (
		  SELECT person, id, "time" AS at, `+by+` AS part, "time" + to_days(?::INTEGER) AS until FROM activity
		  WHERE "name" = ? AND "time" >= ? AND "time" < ?`+where+`
		  QUALIFY row_number() OVER (PARTITION BY person ORDER BY "time", id) = 1
		), later AS (
		  SELECT s.person, s.part, s.until, e."name", e.amount, e.currency, e.id = s.id AS start
		  FROM starts AS s JOIN activity AS e ON e.person = s.person AND e."time" >= s.at AND e."time" < s.until
		)
		SELECT part, until <= ? AS finished, 'people' AS kind, '' AS what, count(*) AS n FROM starts GROUP BY ALL
		UNION ALL
		SELECT part, until <= ?, 'goal', "name", count(DISTINCT person) FROM later
		WHERE NOT start AND "name" IN `+goals+` GROUP BY ALL
		UNION ALL
		SELECT part, until <= ?, 'money', currency, sum(amount)::BIGINT FROM later WHERE amount IS NOT NULL GROUP BY ALL
		ORDER BY n DESC, what`, args, func(rows *sql.Rows, each *row) error {
		return rows.Scan(&each.group, &each.finished, &each.kind, &each.what, &each.count)
	})
	if err != nil {
		return nil, fmt.Errorf("compare %q: %w", asked.Start, err)
	}
	at := map[sql.NullString]*Group{}
	for _, each := range rows {
		group := at[each.group]
		if group == nil {
			group = &Group{
				Group: each.group.String, NoValue: asked.By != "" && !each.group.Valid,
				Finished: newOutcome(asked.Goals), Unfinished: newOutcome(asked.Goals),
			}
			at[each.group] = group
		}
		outcome := &group.Unfinished
		if each.finished {
			outcome = &group.Finished
		}
		outcome.add(each.kind, each.what, each.count)
	}
	return ranked(at), nil
}

func newOutcome(goals []string) Outcome {
	outcome := Outcome{Goals: make([]Reached, len(goals)), Revenue: []Money{}}
	for i, goal := range goals {
		outcome.Goals[i].Goal = goal
	}
	return outcome
}

func (o *Outcome) add(kind, what string, count int64) {
	switch kind {
	case "people":
		o.People = count
	case "money":
		o.Revenue = append(o.Revenue, Money{what, count})
	default:
		for i := range o.Goals {
			if o.Goals[i].Goal == what {
				o.Goals[i].People = count
			}
		}
	}
}

// ranked puts the group with the most people first, and gives the finished their rates.
func ranked(at map[sql.NullString]*Group) []Group {
	groups := make([]Group, 0, len(at))
	for _, group := range at {
		if people := group.Finished.People; people > 0 {
			for i := range group.Finished.Goals {
				rate := float64(group.Finished.Goals[i].People) / float64(people)
				group.Finished.Goals[i].Rate = &rate
			}
		}
		groups = append(groups, *group)
	}
	slices.SortFunc(groups, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.Finished.People, a.Finished.People),
			cmp.Compare(b.Unfinished.People, a.Unfinished.People), later(a.NoValue, b.NoValue),
			strings.Compare(a.Group, b.Group))
	})
	return groups[:min(len(groups), maxRows)]
}

// Judge says, for each goal, which groups differ by more than chance would make them, given how many people are in
// each. Only people whose window is over count. Every pair of groups is a chance to be fooled, so the more pairs, the
// less likely by chance a difference must be.
func Judge(goals []string, groups []Group) []Verdict {
	tested := []Group{}
	for _, group := range groups {
		if group.Finished.People > 0 && len(tested) < maxTested {
			tested = append(tested, group)
		}
	}
	verdicts := make([]Verdict, len(goals))
	for i, goal := range goals {
		verdicts[i] = Verdict{Goal: goal}
		if len(tested) < 2 { //nolint:mnd // One group has nothing to differ from.
			verdicts[i].Says = "Nothing to compare yet: fewer than two groups have people whose window is over."
			continue
		}
		found := differences(tested, i)
		verdicts[i].Differs = len(found) > 0
		if verdicts[i].Differs {
			verdicts[i].Says = strings.Join(found, " ") + " Any other difference is too small for this many people to " +
				"mean anything."
			continue
		}
		verdicts[i].Says = "Too few people to tell the groups apart: chance alone could make every difference there is. " +
			"Don't decide on it."
	}
	return verdicts
}

func differences(groups []Group, goal int) []string {
	const two = 2
	pairs := float64(len(groups)*(len(groups)-1)) / two
	var found []string
	for i := range groups {
		for j := i + 1; j < len(groups); j++ {
			high, low := &groups[i], &groups[j]
			if *high.Finished.Goals[goal].Rate < *low.Finished.Goals[goal].Rate {
				high, low = low, high
			}
			odds := fisher(high.Finished.Goals[goal].People, high.Finished.People,
				low.Finished.Goals[goal].People, low.Finished.People)
			if odds*pairs < chance {
				found = append(found, fmt.Sprintf(
					"%s is higher than %s: %s against %s, which chance alone would rarely make (p = %.2g).",
					high.name(), low.name(), share(high.Finished, goal), share(low.Finished, goal), odds))
			}
		}
	}
	return found
}

func share(outcome Outcome, goal int) string {
	const percent = 100
	reached := outcome.Goals[goal]
	return fmt.Sprintf("%d of %d, %.1f%%", reached.People, outcome.People, *reached.Rate*percent)
}

// fisher is how likely chance alone is to split those who reached a goal at least this unevenly between two groups:
// Fisher's exact test, two-sided, which holds for a handful of people too.
func fisher(reachedA, peopleA, reachedB, peopleB int64) float64 {
	reached, people := reachedA+reachedB, peopleA+peopleB
	likelihood := func(inA int64) float64 {
		return math.Exp(choose(reached, inA) + choose(people-reached, peopleA-inA) - choose(people, peopleA))
	}
	const rounding = 1 + 1e-7
	seen, total := likelihood(reachedA)*rounding, 0.0
	for inA := max(0, peopleA-(people-reached)); inA <= min(reached, peopleA); inA++ {
		if each := likelihood(inA); each <= seen {
			total += each
		}
	}
	return min(total, 1)
}

// choose is the logarithm of how many ways there are to pick k of n.
func choose(n, k int64) float64 {
	factorial := func(of int64) float64 {
		log, _ := math.Lgamma(float64(of) + 1)
		return log
	}
	return factorial(n) - factorial(k) - factorial(n-k)
}
