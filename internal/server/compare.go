package server

import (
	"context"
	"net/http"
	"time"

	"github.com/meoyawn/duckfunnel/internal/domain"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxGoals       = 10
	maxWindow      = 366
	defaultWindow  = 7
	compareTitle   = "Compare outcomes"
	compareExplain = "What people did within a number of days after an event, group by group: such as after " +
		"sequence_started, by variant, who paid within 14 days. A person counts once, from their first start event in " +
		"the range, in that event's group; the goals and the money are what came after it, so groups treated at " +
		"different times are compared over the same time. Start from the event that put people in their group, never " +
		"from what they were then sent. finished are the people whose window is over, with the rate that reached each " +
		"goal; unfinished still have time, and must not be compared. Revenue is what they paid within the window, " +
		"refunds in it taken off. verdicts say for each goal whether any difference between groups is more than chance " +
		"would make with this many people (Fisher's exact test, corrected for the number of pairs, among the 10 largest " +
		"groups): when differs is false, tell the person there is no difference to act on yet. Revenue is not tested: a " +
		"few payers make it swing."
)

type compareInput struct {
	Start string            `json:"start" jsonschema:"the event people are counted from, such as sequence_started"`
	Where map[string]string `json:"where,omitempty" jsonschema:"properties the start event must have, each as text"`
	By    string            `json:"by,omitempty" jsonschema:"the start event's property to group by, such as variant"`
	Goals []string          `json:"goals" jsonschema:"1 to 10 events to look for after it, such as paid"`
	Days  int               `json:"days,omitempty" jsonschema:"days after the start event a goal counts in; 7"`
	From  string            `json:"from,omitempty" jsonschema:"first day of start events, like 2026-11-01"`
	To    string            `json:"to,omitempty" jsonschema:"last day of start events, like 2026-11-30"`
}

type compareReport struct {
	Start    string              `json:"start"`
	Where    map[string]string   `json:"where,omitempty"`
	By       string              `json:"by,omitempty"`
	Days     int                 `json:"days"`
	From     string              `json:"from"`
	To       string              `json:"to"`
	Groups   []warehouse.Group   `json:"groups"`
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
	names := []string{}
	if c.By != "" {
		names = append(names, c.By)
	}
	for name := range c.Where {
		names = append(names, name)
	}
	for _, name := range names {
		if !propertyKey.MatchString(name) {
			return refuse(http.StatusBadRequest, "property %q must be snake_case", cut(name, maxName))
		}
	}
	if c.Days < 1 || c.Days > maxWindow {
		return refuse(http.StatusBadRequest, "days %d must be 1 to %d", c.Days, maxWindow)
	}
	return nil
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
	asked, err := namedRange(input.From, input.To)
	if err != nil {
		return nil, nil, err
	}
	groups, err := s.warehouse.Compare(ctx, warehouse.Comparison{
		Start: input.Start, Where: input.Where, By: input.By, Goals: input.Goals, Days: input.Days,
	}, asked, time.Now().UTC())
	if err != nil {
		return nil, nil, s.toolError(ctx, err)
	}
	answer := &compareReport{
		Start: input.Start, Where: input.Where, By: input.By, Days: input.Days,
		From: asked.From.Format(dateLayout), To: asked.To.Format(dateLayout), Groups: groups,
	}
	if input.By != "" {
		answer.Verdicts = warehouse.Judge(input.Goals, groups)
	}
	return nil, answer, nil
}
