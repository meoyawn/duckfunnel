package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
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
	source    string
	names     []warehouse.Alias
	since     time.Time
	last      time.Time
	path      string
	country   string
	os        string
	osVersion string
	browser   string
	device    string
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
		osVersion: given(sent.OsVersion), browser: given(sent.Browser), device: string(given(sent.Device)),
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
	if f.client.Kind == domain.ClientPublic() && isReviewerAddress(f.caller) {
		return nil, nil
	}
	agent := given(sent.UserAgent)
	if agent != "" && isBot(agent) {
		return nil, nil
	}
	resolved := resolveClient(agent, one.os, one.osVersion, one.browser, one.device)
	one.os, one.osVersion, one.browser, one.device = resolved.os, resolved.osVersion, resolved.browser, resolved.device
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
	return allowedPlace(one.country, one.os, one.device)
}

type onlineSystem struct {
	OS     string `json:"os"`
	People int    `json:"people"`
}

type onlineDevice struct {
	Device string `json:"device"`
	People int    `json:"people"`
}

type onlineBrowser struct {
	Browser string `json:"browser"`
	People  int    `json:"people"`
}

type onlineSource struct {
	Source   string          `json:"source"`
	People   int             `json:"people"`
	Systems  []onlineSystem  `json:"systems"`
	Devices  []onlineDevice  `json:"devices"`
	Browsers []onlineBrowser `json:"browsers,omitempty"`
}

type onlinePerson struct {
	// Person is who they are, when an event has said so.
	Person    *string `json:"person"`
	Source    string  `json:"source"`
	Path      string  `json:"path"`
	Country   string  `json:"country"`
	OS        string  `json:"os"`
	OSVersion string  `json:"osVersion"`
	Browser   string  `json:"browser"`
	Device    string  `json:"device"`
	Since     string  `json:"since"`
}

type onlineReport struct {
	People int `json:"people"`
	// Devices splits everyone by what they have in front of them. Someone on two is in both.
	Devices  []onlineDevice  `json:"devices"`
	Browsers []onlineBrowser `json:"browsers,omitempty"`
	Sources  []onlineSource  `json:"sources"`
	// Rows is one per person and client, the latest to come first.
	Rows []onlinePerson `json:"rows"`
}

func makeOnline(ctx context.Context, from *presence, open *warehouse.Warehouse) (*onlineReport, error) {
	all, sources := from.now(time.Now().UTC())
	var names []warehouse.Alias
	for _, one := range all {
		names = append(names, one.names...)
	}
	known, err := open.FindPeople(ctx, names)
	if err != nil {
		return nil, err
	}
	answer := &onlineReport{Sources: []onlineSource{}, Rows: []onlinePerson{}}
	people, devices, browsers, bySource := crowd{}, groups{}, groups{}, map[string]*onSource{}
	for _, source := range sources {
		bySource[source] = &onSource{crowd{}, groups{}, groups{}, groups{}}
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
		devices.add(one.device, who)
		if one.browser != "" {
			browsers.add(one.browser, who)
		}
		on.add(who, one)
	}
	answer.People = len(people)
	answer.Devices = counted(devices, func(device string, people int) onlineDevice { return onlineDevice{device, people} })
	if len(browsers) > 0 {
		answer.Browsers = counted(browsers,
			func(browser string, people int) onlineBrowser { return onlineBrowser{browser, people} })
	}
	for _, source := range sources {
		answer.Sources = append(answer.Sources, bySource[source].report(source))
	}
	return answer, nil
}

// crowd is people, each once.
type crowd map[string]bool

// groups is the people of each part of a split, such as each system.
type groups map[string]crowd

func (g groups) add(part, who string) {
	if g[part] == nil {
		g[part] = crowd{}
	}
	g[part][who] = true
}

// counted lists the parts, the most people first.
func counted[T any](g groups, each func(part string, people int) T) []T {
	parts := slices.SortedFunc(maps.Keys(g), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(g[b]), len(g[a])), strings.Compare(a, b))
	})
	found := make([]T, 0, len(parts))
	for _, part := range parts {
		found = append(found, each(part, len(g[part])))
	}
	return found
}

// onSource is the people of one client, and of each system, device and browser there.
type onSource struct {
	people   crowd
	systems  groups
	devices  groups
	browsers groups
}

func (o *onSource) add(who string, one here) {
	o.people[who] = true
	o.systems.add(one.os, who)
	o.devices.add(one.device, who)
	if one.browser != "" {
		o.browsers.add(one.browser, who)
	}
}

func (o *onSource) report(source string) onlineSource {
	var browsers []onlineBrowser
	if len(o.browsers) > 0 {
		browsers = counted(o.browsers,
			func(browser string, people int) onlineBrowser { return onlineBrowser{browser, people} })
	}
	return onlineSource{
		Source: source, People: len(o.people),
		Systems:  counted(o.systems, func(system string, people int) onlineSystem { return onlineSystem{system, people} }),
		Devices:  counted(o.devices, func(device string, people int) onlineDevice { return onlineDevice{device, people} }),
		Browsers: browsers,
	}
}

func (h here) row(found *warehouse.FoundPerson) onlinePerson {
	row := onlinePerson{
		Source: h.source, Path: h.path, Country: h.country, OS: h.os, OSVersion: h.osVersion,
		Browser: h.browser, Device: h.device, Since: h.since.Format(time.RFC3339),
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
	_, open, err := s.viewing(r)
	if err != nil {
		return nil, err
	}
	return makeOnline(r.Context(), s.presence, open)
}
