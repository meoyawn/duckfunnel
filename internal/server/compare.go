package server

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/meoyawn/duckfunnel/internal/domain"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxGoals       = 10
	maxRanges      = 10
	maxWindow      = 366
	defaultWindow  = 7
	compareTitle   = "Compare outcomes"
	compareExplain = "What people did within a number of days after an event, in ranges of days side by side: such as " +
		"who paid within 14 days of signing up, before a change shipped and after it. A person counts once, from their " +
		"first start event in the ranges, in that event's range; the goals and the money are what came after it, so " +
		"everyone is given the same time. Start from the event the change comes after, never from what the change does: " +
		"for an email, from what triggers it, not from its being sent. finished are the people whose window is over, " +
		"with the rate that reached each goal; unfinished still have time, and must not be compared. Revenue is what " +
		"they paid within the window, refunds in it taken off. verdicts, for two ranges or more, say for each goal " +
		"whether any difference between them is more than chance would make with this many people (Fisher's exact test, " +
		"corrected for the number of pairs): when differs is false, tell the person there is no difference to act on " +
		"yet. When it is true, whatever else changed between the ranges may still be why. Revenue is not tested: a few " +
		"payers make it swing."
)

type compareInput struct {
	Start  string            `json:"start" jsonschema:"the event people are counted from, such as signed_up"`
	Where  map[string]string `json:"where,omitempty" jsonschema:"properties the start event must have, each as text"`
	Goals  []string          `json:"goals" jsonschema:"1 to 10 events to look for after it, such as paid"`
	Days   int               `json:"days,omitempty" jsonschema:"days after the start event a goal counts in; 7"`
	Ranges []compareRange    `json:"ranges" jsonschema:"1 to 10 ranges of start events' days, none overlapping another"`
}

type compareRange struct {
	From string `json:"from" jsonschema:"first day, like 2026-11-01"`
	To   string `json:"to" jsonschema:"last day, like 2026-11-30"`
}

type compareReport struct {
	Start    string              `json:"start"`
	Where    map[string]string   `json:"where,omitempty"`
	Days     int                 `json:"days"`
	Ranges   []warehouse.Period  `json:"ranges"`
	Verdicts []warehouse.Verdict `json:"verdicts,omitempty"`
}

func (c compareInput) check() error {
	if len(c.Goals) == 0 || len(c.Goals) > maxGoals {
		return refuse(http.StatusBadRequest, "goals: name 1 to %d, not %d", maxGoals, len(c.Goals))
	}
	for _, name := range append([]string{c.Start}, c.Goals...) {
		if !domain.ValidEventName(name) {
			return refuse(http.StatusBadRequest, "event %q must be snake_case", cut(name, maxName))
		}
	}
	for name := range c.Where {
		if !propertyKey.MatchString(name) {
			return refuse(http.StatusBadRequest, "property %q must be snake_case", cut(name, maxName))
		}
	}
	if c.Days < 1 || c.Days > maxWindow {
		return refuse(http.StatusBadRequest, "days %d must be 1 to %d", c.Days, maxWindow)
	}
	return nil
}

// ranges are the days asked for, in the order they were.
func (c compareInput) ranges() ([]warehouse.Range, error) {
	if len(c.Ranges) == 0 || len(c.Ranges) > maxRanges {
		return nil, refuse(http.StatusBadRequest, "ranges: give 1 to %d, not %d", maxRanges, len(c.Ranges))
	}
	ranges := make([]warehouse.Range, len(c.Ranges))
	for i, each := range c.Ranges {
		found, err := warehouse.NewRange(each.From, each.To)
		if err != nil {
			return nil, refuse(http.StatusBadRequest, "%v", err)
		}
		ranges[i] = found
	}
	ordered := slices.SortedFunc(slices.Values(ranges), func(a, b warehouse.Range) int { return a.From.Compare(b.From) })
	for i := 1; i < len(ordered); i++ {
		if !ordered[i].From.After(ordered[i-1].To) {
			return nil, refuse(http.StatusBadRequest, "ranges overlap on %s", ordered[i].From.Format(dateLayout))
		}
	}
	return ranges, nil
}

func (s *Server) toolCompare(
	ctx context.Context, request *mcp.CallToolRequest, input compareInput,
) (*mcp.CallToolResult, *compareReport, error) {
	if _, err := s.reading(ctx, request); err != nil {
		return nil, nil, s.toolError(ctx, err)
	}
	if input.Days == 0 {
		input.Days = defaultWindow
	}
	if err := input.check(); err != nil {
		return nil, nil, err
	}
	ranges, err := input.ranges()
	if err != nil {
		return nil, nil, err
	}
	periods, err := s.warehouse.Compare(ctx, warehouse.Comparison{
		Start: input.Start, Where: input.Where, Goals: input.Goals, Days: input.Days, Ranges: ranges,
	}, time.Now().UTC())
	if err != nil {
		return nil, nil, s.toolError(ctx, err)
	}
	answer := &compareReport{Start: input.Start, Where: input.Where, Days: input.Days, Ranges: periods}
	if len(periods) > 1 {
		answer.Verdicts = warehouse.Judge(input.Goals, periods)
	}
	return nil, answer, nil
}
