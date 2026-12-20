package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	maxFunnels       = 20
	maxSteps         = 12
	maxStepEvents    = 20
	maxLabel         = 60
	maxWindowDays    = 365
	maxConfigEvents  = 50
	maxHiddenEmails  = 100
	maxEmail         = 254
	defaultWindow    = 30
	defaultVisitName = "page_viewed"
)

var eventName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// ValidEventName reports whether a name is snake_case and short.
func ValidEventName(name string) bool { return eventName.MatchString(name) }

// Step is one stage of a funnel: any of its events counts, from any of its sources.
type Step struct {
	Label   string   `json:"label"`
	Events  []string `json:"events"`
	Sources []string `json:"sources,omitempty"`
}

// Funnel is a list of steps a person goes through, from the first within WindowDays of it.
type Funnel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	WindowDays int    `json:"windowDays"`
	// AnyOrder lets the steps after the first be taken in any order: a step counts whoever took it and every step
	// before it, whichever came first, such as people who pay before they make anything. Otherwise each step counts
	// only once the one before it was taken.
	AnyOrder bool   `json:"anyOrder,omitempty"`
	Steps    []Step `json:"steps"`
}

// Config is what a project's reports mean by a visit, an active person and a funnel.
type Config struct {
	// VisitEvents make a person a visitor: traffic, not product use.
	VisitEvents []string `json:"visitEvents"`
	// ActiveEvents make a person active, in DAU, WAU and MAU.
	ActiveEvents []string `json:"activeEvents"`
	Funnels      []Funnel `json:"funnels"`
	// HiddenEmails keep the project's own people out of the reports from the moment they sign up: an address, or
	// every address at a domain written as @domain. An address is only compared as it arrives, never kept.
	HiddenEmails []string `json:"hiddenEmails,omitempty"`
}

// Hides says whether people with an address stay out of the reports.
func (c Config) Hides(email string) bool {
	address := strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(address, "@")
	if at < 0 {
		return false
	}
	return slices.ContainsFunc(c.HiddenEmails, func(rule string) bool {
		rule = strings.ToLower(strings.TrimSpace(rule))
		return rule == address || rule == address[at:]
	})
}

// DefaultConfig is what a new project starts with.
func DefaultConfig() Config {
	return Config{
		VisitEvents:  []string{defaultVisitName},
		ActiveEvents: []string{},
		Funnels: []Funnel{{
			ID: "main", Name: "Visit to paid", WindowDays: defaultWindow,
			Steps: []Step{
				{Label: "Visited", Events: []string{defaultVisitName}},
				{Label: "Signed up", Events: []string{"signed_up"}},
				{Label: "Paid", Events: []string{"paid"}},
			},
		}},
	}
}

// Funnel finds a funnel by its ID; an empty ID is the first one.
func (c Config) Funnel(id string) (Funnel, error) {
	if len(c.Funnels) == 0 {
		return Funnel{}, fmt.Errorf("funnel %q: the project has no funnels", id)
	}
	if id == "" {
		return c.Funnels[0], nil
	}
	at := slices.IndexFunc(c.Funnels, func(f Funnel) bool { return f.ID == id })
	if at < 0 {
		return Funnel{}, fmt.Errorf("funnel %q is not in the project", id)
	}
	return c.Funnels[at], nil
}

// Validate rejects a config the reports could not run.
func (c Config) Validate() error {
	if err := validEvents("visitEvents", c.VisitEvents, maxConfigEvents); err != nil {
		return err
	}
	if err := validEvents("activeEvents", c.ActiveEvents, maxConfigEvents); err != nil {
		return err
	}
	if err := validHiddenEmails(c.HiddenEmails); err != nil {
		return err
	}
	if len(c.Funnels) > maxFunnels {
		return fmt.Errorf("funnels: %d is more than %d", len(c.Funnels), maxFunnels)
	}
	seen := map[string]bool{}
	for _, funnel := range c.Funnels {
		if seen[funnel.ID] {
			return fmt.Errorf("funnel id %q is used twice", funnel.ID)
		}
		seen[funnel.ID] = true
		if err := funnel.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func validHiddenEmails(rules []string) error {
	if len(rules) > maxHiddenEmails {
		return fmt.Errorf("hiddenEmails: %d is more than %d", len(rules), maxHiddenEmails)
	}
	for _, rule := range rules {
		at := strings.LastIndex(rule, "@")
		if at < 0 || at == len(rule)-1 || len(rule) > maxEmail || strings.ContainsAny(rule, " \t\r\n") {
			return fmt.Errorf("hiddenEmails: %q is neither an address nor an @domain", rule)
		}
	}
	return nil
}

// Validate rejects a funnel the reports could not run.
func (f Funnel) Validate() error {
	if f.ID == "" || len(f.ID) > maxLabel {
		return fmt.Errorf("funnel id %q must be 1 to %d characters", f.ID, maxLabel)
	}
	if strings.TrimSpace(f.Name) == "" || len(f.Name) > maxLabel {
		return fmt.Errorf("funnel %q: name must be 1 to %d characters", f.ID, maxLabel)
	}
	if f.WindowDays < 1 || f.WindowDays > maxWindowDays {
		return fmt.Errorf("funnel %q: windowDays %d must be 1 to %d", f.ID, f.WindowDays, maxWindowDays)
	}
	if len(f.Steps) < 1 || len(f.Steps) > maxSteps {
		return fmt.Errorf("funnel %q: %d steps must be 1 to %d", f.ID, len(f.Steps), maxSteps)
	}
	for _, step := range f.Steps {
		if err := step.validate(); err != nil {
			return fmt.Errorf("funnel %q: %w", f.ID, err)
		}
	}
	return nil
}

func (s Step) validate() error {
	if strings.TrimSpace(s.Label) == "" || len(s.Label) > maxLabel {
		return fmt.Errorf("step label %q must be 1 to %d characters", s.Label, maxLabel)
	}
	if len(s.Events) == 0 {
		return fmt.Errorf("step %q has no events", s.Label)
	}
	if len(s.Sources) > maxStepEvents {
		return fmt.Errorf("step %q has %d sources, more than %d", s.Label, len(s.Sources), maxStepEvents)
	}
	return validEvents("step "+s.Label, s.Events, maxStepEvents)
}

func validEvents(field string, names []string, limit int) error {
	if len(names) > limit {
		return fmt.Errorf("%s: %d events is more than %d", field, len(names), limit)
	}
	for _, name := range names {
		if !ValidEventName(name) {
			return fmt.Errorf("%s: event %q must be snake_case, 64 characters at most", field, name)
		}
	}
	return nil
}
