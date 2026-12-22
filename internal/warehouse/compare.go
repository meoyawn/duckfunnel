package warehouse

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strings"
	"time"
)

// chance is how likely chance alone may be to make a difference that is still called real.
const chance = 0.05

// Comparison asks what people did after an event, in one range of days against others.
type Comparison struct {
	// Start is the event each person is counted from: their first in the ranges that has Where's properties.
	Start string
	Where map[string]string
	Goals []string
	// Days is how long after their start event a person has to reach a goal.
	Days int
	// Ranges are the days start events are looked for in. None may overlap another.
	Ranges []Range
}

// Outcome is what some of a range's people did within the window.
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

// Period is the people whose start event was in one range.
type Period struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Finished are the people whose window is over, and Unfinished those who still have time.
	Finished   Outcome `json:"finished"`
	Unfinished Outcome `json:"unfinished"`
}

// Verdict says whether a goal's rates mean anything, for this many people.
type Verdict struct {
	Goal string `json:"goal"`
	// Differs is whether any two ranges differ by more than chance would make them.
	Differs bool   `json:"differs"`
	Says    string `json:"says"`
}

// Compare counts what people did after their start event, for each range.
//
// It counts from the start event, so people who started on different days have had the same time to reach a goal. A
// person is in one range only, the first they started in, so nobody and no money counts twice. The start event is no
// goal of its own, but what it paid is revenue.
func (w *Warehouse) Compare(ctx context.Context, asked Comparison, now time.Time) ([]Period, error) {
	var args []any
	for i, each := range asked.Ranges {
		args = append(args, i, each.From, each.end())
	}
	args = append(args, asked.Days, asked.Start)
	for name, value := range asked.Where {
		args = append(args, "$."+name, value)
	}
	where := strings.Repeat(" AND json_extract_string(e.properties, ?) = ?", len(asked.Where))
	goals, goalArgs := in(asked.Goals)
	args = append(append(append(args, now, now), goalArgs...), now)
	type row struct {
		part       int
		finished   bool
		kind, what string
		count      int64
	}
	const columns = 3
	rows, err := collect(ctx, w.db, `
		WITH ranges(part, lower, upper) AS (VALUES `+marks(len(asked.Ranges), columns)+`), starts AS (
		  SELECT e.person, e.id, r.part, e."time" AS at, e."time" + to_days(?::INTEGER) AS until
		  FROM activity AS e JOIN ranges AS r ON e."time" >= r.lower AND e."time" < r.upper
		  WHERE e."name" = ?`+where+`
		  QUALIFY row_number() OVER (PARTITION BY e.person ORDER BY e."time", e.id) = 1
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
		return rows.Scan(&each.part, &each.finished, &each.kind, &each.what, &each.count)
	})
	if err != nil {
		return nil, fmt.Errorf("compare %q: %w", asked.Start, err)
	}
	periods := make([]Period, len(asked.Ranges))
	for i, each := range asked.Ranges {
		periods[i] = Period{
			From: each.From.Format(dateFormat), To: each.To.Format(dateFormat),
			Finished: newOutcome(asked.Goals), Unfinished: newOutcome(asked.Goals),
		}
	}
	for _, each := range rows {
		outcome := &periods[each.part].Unfinished
		if each.finished {
			outcome = &periods[each.part].Finished
		}
		outcome.add(each.kind, each.what, each.count)
	}
	for i := range periods {
		periods[i].Finished.rate()
	}
	return periods, nil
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

func (o *Outcome) rate() {
	for i := range o.Goals {
		if o.People > 0 {
			rate := float64(o.Goals[i].People) / float64(o.People)
			o.Goals[i].Rate = &rate
		}
	}
}

// Judge says, for each goal, which ranges differ by more than chance would make them, given how many people are in
// each. Only people whose window is over count. Every pair of ranges is a chance to be fooled, so the more pairs, the
// less likely by chance a difference must be.
func Judge(goals []string, periods []Period) []Verdict {
	tested := []Period{}
	for _, period := range periods {
		if period.Finished.People > 0 {
			tested = append(tested, period)
		}
	}
	verdicts := make([]Verdict, len(goals))
	for i, goal := range goals {
		verdicts[i] = Verdict{Goal: goal}
		if len(tested) < 2 { //nolint:mnd // One range has nothing to differ from.
			verdicts[i].Says = "Nothing to compare yet: fewer than two ranges have people whose window is over."
			continue
		}
		found := differences(tested, i)
		verdicts[i].Differs = len(found) > 0
		if verdicts[i].Differs {
			verdicts[i].Says = strings.Join(found, " ") + " Any other difference is too small for this many people to " +
				"mean anything."
			continue
		}
		verdicts[i].Says = "Too few people to tell the ranges apart: chance alone could make every difference there is. " +
			"Don't decide on it."
	}
	return verdicts
}

func differences(periods []Period, goal int) []string {
	const two = 2
	pairs := float64(len(periods)*(len(periods)-1)) / two
	var found []string
	for i := range periods {
		for j := i + 1; j < len(periods); j++ {
			high, low := &periods[i], &periods[j]
			if *high.Finished.Goals[goal].Rate < *low.Finished.Goals[goal].Rate {
				high, low = low, high
			}
			odds := fisher(high.Finished.Goals[goal].People, high.Finished.People,
				low.Finished.Goals[goal].People, low.Finished.People)
			if odds*pairs < chance {
				found = append(found, fmt.Sprintf(
					"%s to %s is higher than %s to %s: %s against %s, which chance alone would rarely make (p = %.2g).",
					high.From, high.To, low.From, low.To, share(high.Finished, goal), share(low.Finished, goal), odds))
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

// fisher is how likely chance alone is to split those who reached a goal at least this unevenly between two ranges:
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
