package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/meoyawn/duckfunnel/internal/control"
	"github.com/meoyawn/duckfunnel/internal/domain"
	"github.com/meoyawn/duckfunnel/internal/openapi"
	"github.com/meoyawn/duckfunnel/internal/warehouse"
)

const (
	maxIngestBody    = 1 << 20
	maxServerBatch   = 500
	maxPublicBatch   = 100
	maxIdentifier    = 200
	maxProperties    = 20
	maxProperty      = 300
	maxVersion       = 40
	maxFuture        = 5 * time.Minute
	maxPublicAge     = 30 * 24 * time.Hour
	earliestYear     = 2015
	useRecordedEvery = 5 * time.Minute
)

var (
	countryCode  = regexp.MustCompile(`^[A-Z]{2}$`)
	currencyCode = regexp.MustCompile(`^[a-z]{3}$`)
	propertyKey  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	systems      = []string{osIOS, osAndroid, osMacOS, osWindows, osLinux, osChrome}
)

func (s *Server) routeIngest(mux *http.ServeMux) {
	events := crossOrigin(s.asClient(s.takeEvents))
	online := crossOrigin(s.asClient(s.sayOnline))
	// Neutral paths avoid ad-blocker rules such as EasyPrivacy's `://analytics.*/event`.
	mux.HandleFunc("POST /v1/in", events)
	mux.HandleFunc("POST /v1/here", online)
	// Older clients still send to these paths.
	mux.HandleFunc("POST /v1/events", events)
	mux.HandleFunc("POST /v1/online", online)
	mux.HandleFunc("POST /v1/forget", crossOrigin(s.asClient(s.forget)))
	mux.HandleFunc("OPTIONS /v1/{operation}", preflight)
}

// crossOrigin lets an app in a browser send from its own page, whatever its
// origin: a client's ID and secret in Authorization or its key in the URL let
// a request in, never a cookie or anything else a browser adds by itself, so
// any page may.
func crossOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		next(w, r)
	}
}

// preflight answers a browser asking first whether a page may send.
func preflight(w http.ResponseWriter, _ *http.Request) {
	header := w.Header()
	header.Set("Access-Control-Allow-Origin", "*")
	header.Set("Access-Control-Allow-Methods", "POST")
	header.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	// As long as browsers keep an answer: Chrome two hours, Firefox a day.
	header.Set("Access-Control-Max-Age", "86400")
	w.WriteHeader(http.StatusNoContent)
}

// sender is a client that proved itself, and its project.
type sender struct {
	client    *control.Client
	project   *control.Project
	warehouse *warehouse.Warehouse
	presence  *presence
	caller    string
}

type clientHandler func(w http.ResponseWriter, r *http.Request, from sender) error

// asClient lets a request in with a client's ID and secret.
func (s *Server) asClient(next clientHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxIngestBody)
		from, err := s.sender(r)
		if err == nil {
			err = next(w, r, from)
		}
		if err == nil {
			return
		}
		if known, ok := errors.AsType[*problem](err); ok && known.status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Basic realm="duckfunnel"`)
		}
		s.answerError(w, r, err)
	}
}

func (s *Server) sender(r *http.Request) (sender, error) {
	caller, now := s.caller(r), time.Now()
	id, secret, ok := r.BasicAuth()
	inURL := false
	if key := r.URL.Query().Get("key"); !ok && key != "" {
		// A page leaving can still send with sendBeacon or fetch's keepalive, but
		// only what needs no preflight: no Authorization, so the key rides here.
		id, secret, ok = strings.Cut(key, ":")
		inURL = true
	}
	if !ok {
		return sender{}, refuse(http.StatusUnauthorized,
			"send the client's ID and secret as HTTP Basic credentials, or a public client's as ?key=ID:SECRET")
	}
	client, err := s.authenticate(r.Context(), caller, id, secret)
	if err != nil {
		return sender{}, err
	}
	if inURL && client.Kind != domain.ClientPublic() {
		// A URL is logged and kept along the way; only a published secret may be in one.
		return sender{}, refuse(http.StatusUnauthorized, "a server client's secret goes in Authorization, never in a URL")
	}
	if client.Kind == domain.ClientPublic() && (!s.limits.allow("public "+caller, publicPerSecond, publicBurst) ||
		!s.limits.allow("client "+client.ID, publicTotalPerSecond, publicTotalBurst)) {
		return sender{}, refuse(http.StatusTooManyRequests, "too many requests, slow down")
	}
	if s.recordUse(client.ID, now) {
		if err := s.control.UseClient(r.Context(), client.ID); err != nil {
			return sender{}, err
		}
	}
	return sender{client, s.project, s.warehouse, s.presence, caller}, nil
}

// authenticate finds the client in memory; only an ID or a secret that is not there, so new from the command line or
// wrong, costs a lookup.
func (s *Server) authenticate(ctx context.Context, caller, id, secret string) (*control.Client, error) {
	wrong := refuse(http.StatusUnauthorized, "no client has this ID and secret")
	if client, ok := s.client(id, secret); ok {
		return client, nil
	}
	if !s.limits.allow("guess "+caller, guessPerSecond, guessBurst) {
		return nil, refuse(http.StatusTooManyRequests, "too many wrong secrets, slow down")
	}
	if err := s.loadClients(ctx); err != nil {
		return nil, err
	}
	client, ok := s.client(id, secret)
	if !ok {
		return nil, wrong
	}
	return client, nil
}

func (s *Server) takeEvents(w http.ResponseWriter, r *http.Request, from sender) error {
	body, err := decode[openapi.NewEvents](r)
	if err != nil {
		return err
	}
	limit := maxServerBatch
	if from.client.Kind == domain.ClientPublic() {
		limit = maxPublicBatch
	}
	if len(body.Events) == 0 || len(body.Events) > limit {
		return refuse(http.StatusBadRequest, "events: send 1 to %d, not %d", limit, len(body.Events))
	}
	if slices.ContainsFunc(body.Events, func(sent openapi.NewEvent) bool { return given(sent.Email) != "" }) {
		// Which addresses are hidden is the project's config as it is now, not as it was at start.
		if from.project, err = s.control.Project(r.Context()); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	var answer openapi.Stored
	events := make([]warehouse.Event, 0, len(body.Events))
	for i, sent := range body.Events {
		event, err := from.event(sent, now)
		if err != nil {
			return refuse(http.StatusBadRequest, "events[%d]: %v", i, err)
		}
		if event == nil {
			answer.Dropped++
			continue
		}
		events = append(events, *event)
	}
	if len(events) > 0 {
		stored, err := from.warehouse.Store(r.Context(), events)
		if err != nil {
			return err
		}
		answer.Accepted, answer.Duplicate = int64(stored.Accepted), int64(stored.Duplicate)
	}
	respond(w, answer)
	return nil
}

// event checks what was sent and makes it an event; nil means it is dropped.
func (f sender) event(sent openapi.NewEvent, now time.Time) (*warehouse.Event, error) {
	if err := f.allowed(sent); err != nil {
		return nil, err
	}
	if f.client.Kind == domain.ClientPublic() && isReviewerAddress(f.caller) {
		return nil, nil
	}
	agent := given(sent.UserAgent)
	if isBot(agent) {
		return nil, nil
	}
	at, keep, err := f.when(sent.Time, now)
	if err != nil || !keep {
		return nil, err
	}
	resolved := resolveClient(
		agent, string(given(sent.Os)), given(sent.OsVersion), given(sent.Browser), string(given(sent.Device)),
	)
	event := &warehouse.Event{
		// The same event sent twice, by the same client, is one event.
		ID:   uuid.NewSHA1(uuid.NameSpaceURL, []byte(f.project.ID+"/"+f.client.Name+"/"+sent.Id)),
		Time: at, Received: now, Source: f.client.Name, Name: sent.Name,
		Visitor: given(sent.Visitor), Install: given(sent.Install), Account: given(sent.Account),
		Country: given(sent.Country), OS: resolved.os, OSVersion: resolved.osVersion,
		Browser: resolved.browser, Device: resolved.device,
		AppVersion: cut(given(sent.AppVersion), maxVersion), Amount: sent.Amount, Currency: given(sent.Currency),
	}
	if email := given(sent.Email); email != "" {
		event.Email, event.Hide = f.project.HashEmail(email), f.project.Config.Hides(email)
	}
	if address := given(sent.Url); address != "" {
		page, err := wholeURL(address)
		if err != nil {
			return nil, err
		}
		event.Path, event.Touch = visit(page, given(sent.Referrer))
	}
	event.Properties, err = properties(given(sent.Properties))
	return event, err
}

func wholeURL(address string) (*url.URL, error) {
	page, err := url.Parse(address)
	if err != nil || page.Host == "" {
		return nil, fmt.Errorf("url %q is not a whole URL", cut(address, maxPath))
	}
	return page, nil
}

// given is what was sent, or nothing.
func given[T any](field *T) T {
	if field == nil {
		var nothing T
		return nothing
	}
	return *field
}

// allowed checks the parts that do not depend on the clock.
func (f sender) allowed(sent openapi.NewEvent) error {
	if sent.Id == "" || len(sent.Id) > maxIdentifier {
		return fmt.Errorf("id %q must be 1 to %d characters", cut(sent.Id, maxIdentifier), maxIdentifier)
	}
	if !domain.ValidEventName(sent.Name) {
		return fmt.Errorf("name %q must be snake_case, 64 characters at most", cut(sent.Name, maxIdentifier))
	}
	if f.client.Kind == domain.ClientPublic() {
		if err := f.allowedPublic(sent); err != nil {
			return err
		}
	}
	said := false
	for field, value := range map[string]string{
		"visitor": given(sent.Visitor), "install": given(sent.Install),
		"account": given(sent.Account), "email": given(sent.Email),
	} {
		if len(value) > maxIdentifier {
			return fmt.Errorf("%s is longer than %d characters", field, maxIdentifier)
		}
		said = said || value != ""
	}
	if !said {
		return errors.New("visitor, install, account, email: one of them must say who did it")
	}
	return allowedDetails(sent)
}

func (f sender) allowedPublic(sent openapi.NewEvent) error {
	if !slices.Contains(f.client.Events, sent.Name) {
		return fmt.Errorf("name %q is not one this client may send", sent.Name)
	}
	if given(sent.Visitor) != "" || given(sent.Account) != "" || given(sent.Email) != "" || sent.Amount != nil {
		return errors.New("visitor, account, email, amount: a public client may not say who someone is or what they paid")
	}
	return nil
}

func allowedDetails(sent openapi.NewEvent) error {
	if err := allowedPlace(given(sent.Country), string(given(sent.Os)), string(given(sent.Device))); err != nil {
		return err
	}
	currency := given(sent.Currency)
	if sent.Amount != nil && !currencyCode.MatchString(currency) {
		return fmt.Errorf("currency %q must be three small letters when there is an amount", cut(currency, maxVersion))
	}
	if sent.Amount == nil && currency != "" {
		return fmt.Errorf("currency %q has no amount", cut(currency, maxVersion))
	}
	return nil
}

func allowedPlace(country, system, device string) error {
	if country != "" && !countryCode.MatchString(country) {
		return fmt.Errorf("country %q must be two capital letters", cut(country, maxVersion))
	}
	if system != "" && !slices.Contains(systems, system) {
		return fmt.Errorf("os %q is not one of %s", cut(system, maxVersion), strings.Join(systems, ", "))
	}
	if device != "" && !slices.Contains(devices, device) {
		return fmt.Errorf("device %q is not one of %s", cut(device, maxVersion), strings.Join(devices, ", "))
	}
	return nil
}

func (f sender) when(sent *string, now time.Time) (time.Time, bool, error) {
	if sent == nil {
		return now, true, nil
	}
	at, err := time.Parse(time.RFC3339, *sent)
	if err != nil {
		return at, false, fmt.Errorf("time %q is not a date and a time with its zone", cut(*sent, maxVersion))
	}
	at = at.UTC()
	if f.client.Kind == domain.ClientPublic() {
		// A phone's clock may be wrong; its events must not hold up the rest.
		return at, at.Before(now.Add(maxFuture)) && at.After(now.Add(-maxPublicAge)), nil
	}
	if at.After(now.Add(maxFuture)) || at.Year() < earliestYear {
		return at, false, fmt.Errorf("time %s is in the future or before %d", at.Format(time.RFC3339), earliestYear)
	}
	return at, true, nil
}

func properties(sent map[string]any) (string, error) {
	if len(sent) == 0 {
		return "", nil
	}
	if len(sent) > maxProperties {
		return "", fmt.Errorf("properties: %d is more than %d", len(sent), maxProperties)
	}
	for key, value := range sent {
		if !propertyKey.MatchString(key) {
			return "", fmt.Errorf("property %q must be snake_case, 40 characters at most", cut(key, maxProperty))
		}
		switch each := value.(type) {
		case string:
			if len(each) > maxProperty {
				return "", fmt.Errorf("property %q is longer than %d characters", key, maxProperty)
			}
		case float64, bool:
		default:
			return "", fmt.Errorf("property %q must be a string, a number or true/false", key)
		}
	}
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(sent); err != nil {
		return "", fmt.Errorf("encode properties: %w", err)
	}
	return strings.TrimSpace(text.String()), nil
}

// forget deletes a person; a public client may only take back what an install sent.
func (s *Server) forget(w http.ResponseWriter, r *http.Request, from sender) error {
	body, err := decode[openapi.Forget](r)
	if err != nil {
		return err
	}
	if from.client.Kind == domain.ClientPublic() {
		if given(body.Install) == "" || given(body.Account) != "" || given(body.Email) != "" || given(body.Visitor) != "" {
			return refuse(http.StatusBadRequest, "install: a public client may only forget an install")
		}
		from.presence.leave(warehouse.Alias{Kind: domain.AliasInstall(), Value: *body.Install}, from.client.Name)
		err = from.warehouse.ForgetInstall(r.Context(), from.client.Name, *body.Install)
	} else {
		var alias warehouse.Alias
		if alias, err = from.alias(body); err != nil {
			return err
		}
		from.presence.leave(alias, "")
		err = from.warehouse.Forget(r.Context(), alias)
	}
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (f sender) alias(body openapi.Forget) (warehouse.Alias, error) {
	found := []warehouse.Alias{}
	if account := given(body.Account); account != "" {
		found = append(found, warehouse.Alias{Kind: domain.AliasAccount(), Value: account})
	}
	if email := given(body.Email); email != "" {
		found = append(found, warehouse.Alias{Kind: domain.AliasEmail(), Value: f.project.HashEmail(email)})
	}
	if install := given(body.Install); install != "" {
		found = append(found, warehouse.Alias{Kind: domain.AliasInstall(), Value: install})
	}
	if visitor := given(body.Visitor); visitor != "" {
		found = append(found, warehouse.Alias{Kind: domain.AliasVisitor(), Value: visitor})
	}
	if len(found) != 1 {
		return warehouse.Alias{}, refuse(http.StatusBadRequest,
			"account, email, install, visitor: exactly one of them must say whom to forget, not %d", len(found))
	}
	return found[0], nil
}
