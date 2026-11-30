package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/meoyawn/duckfunnel/internal/domain"
	"github.com/meoyawn/duckfunnel/internal/openapi"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
)

const (
	// onlineWindow forgives a client that says it every minute one that got lost.
	onlineWindow = 150 * time.Second
	// maxOnline keeps a flood of made-up installs out of memory.
	maxOnline     = 20_000
	maxOnlineRows = 100
)

// presence is who is here now. A restart forgets it, and a minute later everyone has said it again.
type presence struct {
	mu   sync.Mutex
	here map[string]here
	// sources have had someone, so a client nobody uses right now still shows as 0.
	sources map[string]bool
}

// here is someone with one of the product's clients in front of them.
type here struct {
	source  string
	names   []warehouse.Alias
	since   time.Time
	last    time.Time
	path    string
	country string
	os      string
}

func newPresence() *presence {
	return &presence{here: map[string]here{}, sources: map[string]bool{}}
}

// key tells two people, or one person in two clients, apart.
func (h here) key() string {
	parts := []string{h.source}
	for _, name := range h.names {
		parts = append(parts, name.Kind.String(), name.Value)
	}
	return strings.Join(parts, "\x00")
}

func (p *presence) say(one here) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sources[one.source] = true
	key := one.key()
	if known, ok := p.here[key]; ok && one.last.Sub(known.last) < onlineWindow {
		one.since = known.since
	} else if !ok && len(p.here) >= maxOnline {
		p.sweep(one.last)
		if len(p.here) >= maxOnline {
			return
		}
	}
	p.here[key] = one
}

// leave takes someone out who is to be forgotten.
func (p *presence) leave(name warehouse.Alias, source string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, one := range p.here {
		if slices.Contains(one.names, name) && (source == "" || one.source == source) {
			delete(p.here, key)
		}
	}
}

func (p *presence) sweep(now time.Time) {
	for key, one := range p.here {
		if now.Sub(one.last) >= onlineWindow {
			delete(p.here, key)
		}
	}
}

// now lists who is here, the ones who came last first, and the sources that have ever had someone.
func (p *presence) now(at time.Time) ([]here, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweep(at)
	all := make([]here, 0, len(p.here))
	for _, one := range p.here {
		all = append(all, one)
	}
	slices.SortFunc(all, func(a, b here) int {
		if order := b.since.Compare(a.since); order != 0 {
			return order
		}
		return strings.Compare(a.key(), b.key())
	})
	sources := make([]string, 0, len(p.sources))
	for source := range p.sources {
		sources = append(sources, source)
	}
	slices.Sort(sources)
	return all, sources
}

func (s *Server) sayOnline(w http.ResponseWriter, r *http.Request, from sender) error {
	body, err := decode[openapi.Online](r)
	if err != nil {
		return err
	}
	one, err := from.here(body, time.Now().UTC())
	if err != nil {
		return refuse(http.StatusBadRequest, "%v", err)
	}
	if one != nil {
		from.presence.say(*one)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// here checks what was sent; nil means it is a bot.
func (f sender) here(sent openapi.Online, now time.Time) (*here, error) {
	one := &here{
		source: f.client.Name, since: now, last: now, country: given(sent.Country), os: string(given(sent.Os)),
		names: []warehouse.Alias{
			{Kind: domain.AliasAccount(), Value: given(sent.Account)},
			{Kind: domain.AliasInstall(), Value: given(sent.Install)},
			{Kind: domain.AliasVisitor(), Value: given(sent.Visitor)},
		},
	}
	one.names = slices.DeleteFunc(one.names, func(name warehouse.Alias) bool { return name.Value == "" })
	if err := f.allowedHere(one); err != nil {
		return nil, err
	}
	if agent := given(sent.UserAgent); agent != "" {
		if isBot(agent) {
			return nil, nil
		}
		one.os = cmp.Or(one.os, parseAgent(agent).os)
	}
	if address := given(sent.Url); address != "" {
		page, err := wholeURL(address)
		if err != nil {
			return nil, err
		}
		one.path, _ = visit(page, "")
	}
	return one, nil
}

func (f sender) allowedHere(one *here) error {
	if len(one.names) == 0 {
		return errors.New("visitor, install, account: one of them must say who is here")
	}
	for _, name := range one.names {
		if f.client.Kind == domain.ClientPublic() && name.Kind != domain.AliasInstall() {
			return fmt.Errorf("%s: a public client may not say who someone is", name.Kind)
		}
		if len(name.Value) > maxIdentifier {
			return fmt.Errorf("%s is longer than %d characters", name.Kind, maxIdentifier)
		}
	}
	return allowedPlace(one.country, one.os)
}

type onlineSystem struct {
	OS     string `json:"os"`
	People int    `json:"people"`
}

type onlineSource struct {
	Source  string         `json:"source"`
	People  int            `json:"people"`
	Systems []onlineSystem `json:"systems"`
}

type onlinePerson struct {
	// Person is who they are, when an event has said so.
	Person  *string `json:"person"`
	Source  string  `json:"source"`
	Path    string  `json:"path"`
	Country string  `json:"country"`
	OS      string  `json:"os"`
	Since   string  `json:"since"`
}

type onlineReport struct {
	People  int            `json:"people"`
	Sources []onlineSource `json:"sources"`
	// Rows is one per person and client, the latest to come first.
	Rows []onlinePerson `json:"rows"`
}

func makeOnline(ctx context.Context, open *tenant) (*onlineReport, error) {
	all, sources := open.presence.now(time.Now().UTC())
	var names []warehouse.Alias
	for _, one := range all {
		names = append(names, one.names...)
	}
	known, err := open.warehouse.FindPeople(ctx, names)
	if err != nil {
		return nil, err
	}
	answer := &onlineReport{Sources: []onlineSource{}, Rows: []onlinePerson{}}
	people, bySource := crowd{}, map[string]*onSource{}
	for _, source := range sources {
		bySource[source] = &onSource{crowd{}, map[string]crowd{}}
	}
	for _, one := range all {
		found, who := one.identify(known)
		if found != nil && found.Hidden {
			continue
		}
		on := bySource[one.source]
		if !on.people[who] && len(answer.Rows) < maxOnlineRows {
			answer.Rows = append(answer.Rows, one.row(found))
		}
		people[who] = true
		on.add(who, one.os)
	}
	answer.People = len(people)
	for _, source := range sources {
		answer.Sources = append(answer.Sources, bySource[source].report(source))
	}
	return answer, nil
}

// crowd is people, each once.
type crowd map[string]bool

// onSource is the people of one client, and of each system there.
type onSource struct {
	people  crowd
	systems map[string]crowd
}

func (o *onSource) add(who, system string) {
	o.people[who] = true
	if o.systems[system] == nil {
		o.systems[system] = crowd{}
	}
	o.systems[system][who] = true
}

func (o *onSource) report(source string) onlineSource {
	answer := onlineSource{source, len(o.people), []onlineSystem{}}
	for system, people := range o.systems {
		answer.Systems = append(answer.Systems, onlineSystem{system, len(people)})
	}
	slices.SortFunc(answer.Systems, func(a, b onlineSystem) int {
		return cmp.Or(cmp.Compare(b.People, a.People), strings.Compare(a.OS, b.OS))
	})
	return answer
}

func (h here) row(found *warehouse.FoundPerson) onlinePerson {
	row := onlinePerson{
		Source: h.source, Path: h.path, Country: h.country, OS: h.os, Since: h.since.Format(time.RFC3339),
	}
	if found != nil {
		id := found.ID.String()
		row.Person = &id
	}
	return row
}

// identify finds the person by the most telling name an event has tied to one, and what to count them by.
func (h here) identify(known map[warehouse.Alias]warehouse.FoundPerson) (*warehouse.FoundPerson, string) {
	for _, name := range h.names {
		if found, ok := known[name]; ok {
			return &found, found.ID.String()
		}
	}
	return nil, uuid.NewSHA1(uuid.NameSpaceURL, []byte(h.names[0].Kind.String()+"\x00"+h.names[0].Value)).String()
}

func (s *Server) readOnline(_ http.ResponseWriter, r *http.Request) (any, error) {
	membership, _, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	open, err := s.tenant(r.Context(), membership.Project.ID)
	if err != nil {
		return nil, err
	}
	return makeOnline(r.Context(), open)
}
