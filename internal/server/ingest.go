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

// sentEvent is an event as a client writes it.
type sentEvent struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Time    *time.Time `json:"time"`
	Visitor string     `json:"visitor"`
	Install string     `json:"install"`
	Account string     `json:"account"`
	Email   string     `json:"email"`

	URL       string `json:"url"`
	Referrer  string `json:"referrer"`
	UserAgent string `json:"user_agent"`
	Country   string `json:"country"`

	OS         string         `json:"os"`
	AppVersion string         `json:"app_version"`
	Amount     *int64         `json:"amount"`
	Currency   string         `json:"currency"`
	Properties map[string]any `json:"properties"`
}

type sentEvents struct {
	Events []sentEvent `json:"events"`
}

type ingested struct {
	Accepted  int `json:"accepted"`
	Duplicate int `json:"duplicate"`
	// Dropped are a program's page views, and an app's events from a clock that is far off.
	Dropped int `json:"dropped"`
}

func (s *Server) routeIngest(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/events", s.asClient(s.takeEvents))
	mux.HandleFunc("POST /v1/forget", s.asClient(s.forget))
}

// sender is a client that proved itself, and its project.
type sender struct {
	client    *control.Client
	project   *control.Project
	warehouse *warehouse.Warehouse
}

type clientHandler func(r *http.Request, from sender) (any, error)

// asClient lets a request in with a client's ID and secret.
func (s *Server) asClient(next clientHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxIngestBody)
		from, err := s.sender(r)
		if err != nil {
			if known := (*problem)(nil); errors.As(err, &known) && known.status == http.StatusUnauthorized {
				w.Header().Set("WWW-Authenticate", `Basic realm="duckfunnel"`)
			}
			s.answerError(w, r, err)
			return
		}
		answer, err := next(r, from)
		if err != nil {
			s.answerError(w, r, err)
			return
		}
		respond(w, answer)
	}
}

func (s *Server) sender(r *http.Request) (sender, error) {
	caller := s.caller(r)
	id, secret, ok := r.BasicAuth()
	if !ok {
		return sender{}, refuse(http.StatusUnauthorized, "send the client's ID and secret as HTTP Basic credentials")
	}
	client, err := s.authenticate(r.Context(), caller, id, secret)
	if err != nil {
		return sender{}, err
	}
	if client.Kind == domain.ClientPublic() && (!s.limits.allow("public "+caller, publicPerSecond, publicBurst) ||
		!s.limits.allow("client "+client.ID, publicTotalPerSecond, publicTotalBurst)) {
		return sender{}, refuse(http.StatusTooManyRequests, "too many requests, slow down")
	}
	project, err := s.control.Project(r.Context(), client.ProjectID)
	if err != nil {
		return sender{}, err
	}
	open, err := s.warehouse(project.ID)
	if err != nil {
		return sender{}, err
	}
	if client.Used == nil || time.Since(*client.Used) > useRecordedEvery {
		if err := s.control.UseClient(r.Context(), client.ID); err != nil {
			return sender{}, err
		}
	}
	return sender{client, project, open}, nil
}

func (s *Server) authenticate(ctx context.Context, caller, id, secret string) (*control.Client, error) {
	client, err := s.control.Authenticate(ctx, id, secret)
	if !errors.Is(err, control.ErrNotFound) {
		return client, err
	}
	if !s.limits.allow("guess "+caller, guessPerSecond, guessBurst) {
		return nil, refuse(http.StatusTooManyRequests, "too many wrong secrets, slow down")
	}
	return nil, refuse(http.StatusUnauthorized, "no client has this ID and secret")
}

func (s *Server) takeEvents(r *http.Request, from sender) (any, error) {
	body, err := decode[sentEvents](r)
	if err != nil {
		return nil, err
	}
	limit := maxServerBatch
	if from.client.Kind == domain.ClientPublic() {
		limit = maxPublicBatch
	}
	if len(body.Events) == 0 || len(body.Events) > limit {
		return nil, refuse(http.StatusBadRequest, "events: send 1 to %d, not %d", limit, len(body.Events))
	}
	now := time.Now().UTC()
	var answer ingested
	events := make([]warehouse.Event, 0, len(body.Events))
	for i, sent := range body.Events {
		event, err := from.event(sent, now)
		if err != nil {
			return nil, refuse(http.StatusBadRequest, "events[%d]: %v", i, err)
		}
		if event == nil {
			answer.Dropped++
			continue
		}
		events = append(events, *event)
	}
	if len(events) == 0 {
		return answer, nil
	}
	stored, err := from.warehouse.Store(r.Context(), events)
	if err != nil {
		return nil, err
	}
	answer.Accepted, answer.Duplicate = stored.Accepted, stored.Duplicate
	return answer, nil
}

// event checks what was sent and makes it an event; nil means it is dropped.
func (f sender) event(sent sentEvent, now time.Time) (*warehouse.Event, error) {
	if err := f.allowed(sent); err != nil {
		return nil, err
	}
	if isBot(sent.UserAgent) {
		return nil, nil
	}
	at, keep, err := f.when(sent, now)
	if err != nil || !keep {
		return nil, err
	}
	event := &warehouse.Event{
		// The same event sent twice, by the same client, is one event.
		ID:   uuid.NewSHA1(uuid.NameSpaceURL, []byte(f.project.ID+"/"+f.client.Name+"/"+sent.ID)),
		Time: at, Received: now, Source: f.client.Name, Name: sent.Name,
		Visitor: sent.Visitor, Install: sent.Install, Account: sent.Account,
		Country: sent.Country, OS: sent.OS, AppVersion: cut(sent.AppVersion, maxVersion),
		Amount: sent.Amount, Currency: sent.Currency,
	}
	if sent.Email != "" {
		event.Email = f.project.HashEmail(sent.Email)
	}
	if sent.UserAgent != "" {
		browser := parseAgent(sent.UserAgent)
		event.Browser, event.Device = browser.browser, browser.device
		if event.OS == "" {
			event.OS = browser.os
		}
	}
	if sent.URL != "" {
		page, err := url.Parse(sent.URL)
		if err != nil || page.Host == "" {
			return nil, fmt.Errorf("url %q is not a whole URL", cut(sent.URL, maxPath))
		}
		event.Path, event.Touch = visit(page, sent.Referrer)
	}
	event.Properties, err = properties(sent.Properties)
	return event, err
}

// allowed checks the parts that do not depend on the clock.
func (f sender) allowed(sent sentEvent) error {
	if sent.ID == "" || len(sent.ID) > maxIdentifier {
		return fmt.Errorf("id %q must be 1 to %d characters", cut(sent.ID, maxIdentifier), maxIdentifier)
	}
	if !domain.ValidEventName(sent.Name) {
		return fmt.Errorf("name %q must be snake_case, 64 characters at most", cut(sent.Name, maxIdentifier))
	}
	if f.client.Kind == domain.ClientPublic() {
		if err := f.allowedPublic(sent); err != nil {
			return err
		}
	}
	for field, value := range map[string]string{
		"visitor": sent.Visitor, "install": sent.Install, "account": sent.Account, "email": sent.Email,
	} {
		if len(value) > maxIdentifier {
			return fmt.Errorf("%s is longer than %d characters", field, maxIdentifier)
		}
	}
	if sent.Visitor == "" && sent.Install == "" && sent.Account == "" && sent.Email == "" {
		return errors.New("visitor, install, account, email: one of them must say who did it")
	}
	return allowedDetails(sent)
}

func (f sender) allowedPublic(sent sentEvent) error {
	if !slices.Contains(f.client.Events, sent.Name) {
		return fmt.Errorf("name %q is not one this client may send", sent.Name)
	}
	if sent.Visitor != "" || sent.Account != "" || sent.Email != "" || sent.Amount != nil {
		return errors.New("visitor, account, email, amount: a public client may not say who someone is or what they paid")
	}
	return nil
}

func allowedDetails(sent sentEvent) error {
	if sent.Country != "" && !countryCode.MatchString(sent.Country) {
		return fmt.Errorf("country %q must be two capital letters", cut(sent.Country, maxVersion))
	}
	if sent.OS != "" && !slices.Contains(systems, sent.OS) {
		return fmt.Errorf("os %q is not one of %s", cut(sent.OS, maxVersion), strings.Join(systems, ", "))
	}
	if sent.Amount != nil && !currencyCode.MatchString(sent.Currency) {
		return fmt.Errorf("currency %q must be three small letters when there is an amount", cut(sent.Currency, maxVersion))
	}
	if sent.Amount == nil && sent.Currency != "" {
		return fmt.Errorf("currency %q has no amount", cut(sent.Currency, maxVersion))
	}
	return nil
}

func (f sender) when(sent sentEvent, now time.Time) (time.Time, bool, error) {
	if sent.Time == nil {
		return now, true, nil
	}
	at := sent.Time.UTC()
	if f.client.Kind == domain.ClientPublic() {
		// A phone's clock may be wrong; its events must not hold up the rest.
		return at, at.Before(now.Add(maxFuture)) && at.After(now.Add(-maxPublicAge)), nil
	}
	if at.After(now.Add(maxFuture)) || at.Year() < earliestYear {
		return at, false, fmt.Errorf("time %s is in the future or before %d", at.Format(time.RFC3339), earliestYear)
	}
	return at, true, nil
}

func properties(given map[string]any) (string, error) {
	if len(given) == 0 {
		return "", nil
	}
	if len(given) > maxProperties {
		return "", fmt.Errorf("properties: %d is more than %d", len(given), maxProperties)
	}
	for key, value := range given {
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
	if err := encoder.Encode(given); err != nil {
		return "", fmt.Errorf("encode properties: %w", err)
	}
	return strings.TrimSpace(text.String()), nil
}

type forgetRequest struct {
	Visitor string `json:"visitor"`
	Install string `json:"install"`
	Account string `json:"account"`
	Email   string `json:"email"`
}

// forget deletes a person; a public client may only take back what an install sent.
func (s *Server) forget(r *http.Request, from sender) (any, error) {
	body, err := decode[forgetRequest](r)
	if err != nil {
		return nil, err
	}
	if from.client.Kind == domain.ClientPublic() {
		if body.Install == "" || body.Account != "" || body.Email != "" || body.Visitor != "" {
			return nil, refuse(http.StatusBadRequest, "install: a public client may only forget an install")
		}
		return done{}, from.warehouse.ForgetInstall(r.Context(), from.client.Name, body.Install)
	}
	var alias warehouse.Alias
	switch {
	case body.Account != "":
		alias = warehouse.Alias{Kind: domain.AliasAccount(), Value: body.Account}
	case body.Email != "":
		alias = warehouse.Alias{Kind: domain.AliasEmail(), Value: from.project.HashEmail(body.Email)}
	case body.Install != "":
		alias = warehouse.Alias{Kind: domain.AliasInstall(), Value: body.Install}
	case body.Visitor != "":
		alias = warehouse.Alias{Kind: domain.AliasVisitor(), Value: body.Visitor}
	default:
		return nil, refuse(http.StatusBadRequest, "account, email, install, visitor: one of them must say whom to forget")
	}
	return done{}, from.warehouse.Forget(r.Context(), alias)
}
