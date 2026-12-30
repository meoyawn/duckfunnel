// Package duckfunnel tells a duckfunnel server (its openapi.yaml) what a product's people do, as one of its clients: a
// backend, with a server client, which may say who someone is and what they paid. Import it by name, since formatters
// guess a package's name from its path's last element:
//
//	import duckfunnel "github.com/meoyawn/duckfunnel/sdk/go"
//
//	server, _ := url.Parse("https://huh.example.com")
//	client := duckfunnel.New(server, clientID, clientSecret, duckfunnel.Options{})
//
// A program with an outbox of its own, such as a database table that a job drains, sends each row with
// [Client.Send], which keeps trying until it knows: duckfunnel stores the same event ID from the same client once, so
// sending again is always safe. A program without one tracks with a [Queue], which never blocks and drops what it
// can't send:
//
//	queue := client.Queue(duckfunnel.QueueOptions{Report: logRefusals})
//	defer queue.Close(shutdownCtx)
//	queue.Track(duckfunnel.Event{ID: "signed_up:" + userID, Name: "signed_up", Account: userID})
//
// [Client.Here] says who has the product open now, and [Client.Forget] deletes someone.
//
// Give every event an ID derived from what it records, such as its database row, so a retry or a backfill of the
// same history never counts it twice. A nil *Client and a nil *Queue send nothing, for a program that counts only
// when it is set up to.
package duckfunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/meoyawn/duckfunnel/sdk/go/internal/openapi"
)

const (
	// mostAtOnce is what duckfunnel takes from a server client in one request.
	mostAtOnce  = 500
	sendTimeout = 30 * time.Second
	firstWait   = time.Second
	longestWait = time.Minute
	readBack    = 4096

	defaultWaiting = 10000
	defaultEvery   = 5 * time.Second
)

// Event is one thing someone did. Empty fields are left out.
type Event struct {
	// ID makes sending again safe: duckfunnel stores the same ID from the same client once. Required.
	ID string
	// Name is snake_case, such as signed_up.
	Name string
	// Time is when it happened, at most 5 minutes ahead: when duckfunnel receives it, when zero. A server client may
	// send any time since 2015, so history can be imported with the times it happened.
	Time time.Time
	// Account, Email, Install and Visitor say who did it. An event with two of them makes them one person.
	Account, Email, Install, Visitor string
	// URL is the page's whole URL: its path and utm parameters are kept. Referrer's host is kept.
	URL, Referrer string
	// UserAgent is the browser's, when the event is a browser's. Never the program's own: duckfunnel drops events
	// whose user agent is a bot's or a library's, such as Go-http-client.
	UserAgent string
	// OS is the system of the app someone used, when the event is an app's: ios, android, macos, windows, linux or
	// chromeos. AppVersion is that app's.
	OS, AppVersion string
	// Country is two capital letters, such as DE.
	Country string
	// Amount is money paid, in the currency's minor unit, sent when Currency is set, such as usd.
	Amount   int64
	Currency string
	// Properties are at most 20 snake_case keys, each a string of at most 300 characters, a number or a boolean.
	Properties map[string]any
}

// Result is what duckfunnel did with events sent.
type Result struct {
	// Accepted were stored now, Duplicate before, under the same ID.
	Accepted, Duplicate int
	// Dropped were taken and left out on purpose: a bot's, or a public client's too old or too far ahead.
	Dropped int
	// Refused will never be taken, and why: send them again and they are refused again.
	Refused []Refusal
}

// Refusal is an event duckfunnel will never take.
type Refusal struct {
	ID, Reason string
}

func (r Result) add(other Result) Result {
	return Result{
		Accepted: r.Accepted + other.Accepted, Duplicate: r.Duplicate + other.Duplicate,
		Dropped: r.Dropped + other.Dropped, Refused: append(r.Refused, other.Refused...),
	}
}

// Error is duckfunnel's refusal, which it will give again: of the client itself, such as for a wrong ID or secret, or of
// what [Client.Here] or [Client.Forget] asked. Events are refused one by one, in a [Result].
type Error struct {
	Status int
	Reason string
}

func (e *Error) Error() string {
	return fmt.Sprintf("duckfunnel refused with %d: %s", e.Status, e.Reason)
}

// Options say how a [Client] sends.
type Options struct {
	// Client sends the requests: one that gives up on a request after 30 seconds when nil.
	Client *http.Client
	// AtOnce is how many events go in one request: 500, the most duckfunnel takes, when zero.
	AtOnce int
}

// Client sends events to duckfunnel as one of its clients. Its methods are safe to call from many goroutines.
type Client struct {
	origin     *url.URL
	id, secret string
	http       *http.Client
	atOnce     int
}

// New makes a client of the duckfunnel server at origin, such as https://huh.example.com, with a client's ID and
// secret, as `duckfunnel client` printed them.
func New(origin *url.URL, id, secret string, options Options) *Client {
	client := options.Client
	if client == nil {
		client = &http.Client{Timeout: sendTimeout}
	}
	atOnce := options.AtOnce
	if atOnce <= 0 || atOnce > mostAtOnce {
		atOnce = mostAtOnce
	}
	return &Client{origin: origin, id: id, secret: secret, http: client, atOnce: atOnce}
}

// Send sends events and keeps trying until it knows what became of every one, or ctx ends. It sends the same events
// again on 429, 5xx and a lost connection, waiting longer each time, and splits a batch duckfunnel refuses, so one
// bad event is refused alone. It returns an error only when not every event was settled: duckfunnel refused the
// client itself ([Error]), or ctx ended first. Then send them all again later: the ones it took are stored once.
func (c *Client) Send(ctx context.Context, events ...Event) (Result, error) {
	var result Result
	if c == nil {
		return result, nil
	}
	wire := make([]openapi.NewEvent, 0, len(events))
	for _, event := range events {
		if strings.TrimSpace(event.ID) == "" || strings.TrimSpace(event.Name) == "" {
			result.Refused = append(result.Refused, Refusal{
				ID: event.ID, Reason: "an event needs an ID and a name, so that sending it again is safe",
			})
			continue
		}
		wire = append(wire, event.wire())
	}
	for start := 0; start < len(wire); start += c.atOnce {
		got, err := c.sendBatch(ctx, wire[start:min(start+c.atOnce, len(wire))])
		result = result.add(got)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func (c *Client) sendBatch(ctx context.Context, batch []openapi.NewEvent) (Result, error) {
	var stored openapi.Stored
	err := c.settle(ctx, "in", openapi.NewEvents{Events: batch}, &stored)
	var refused *Error
	if !errors.As(err, &refused) ||
		(refused.Status != http.StatusBadRequest && refused.Status != http.StatusRequestEntityTooLarge) {
		return Result{
			Accepted: int(stored.Accepted), Duplicate: int(stored.Duplicate), Dropped: int(stored.Dropped),
		}, err
	}
	if len(batch) == 1 {
		return Result{Refused: []Refusal{{ID: batch[0].Id, Reason: refused.Reason}}}, nil
	}
	half := len(batch) / 2
	left, err := c.sendBatch(ctx, batch[:half])
	if err != nil {
		return left, err
	}
	right, err := c.sendBatch(ctx, batch[half:])
	return left.add(right), err
}

// Presence is someone who has the product in front of them. At least one of Account, Install and Visitor says who.
type Presence struct {
	Account, Install, Visitor string
	// URL is the page they have open: only its path is kept.
	URL string
	// UserAgent is their browser's, never the program's own: a bot is not online.
	UserAgent string
	// Country is two capital letters, such as DE.
	Country string
}

// Here says someone is here now. Send it once a minute while they are: they count as online until two and a half
// minutes after the last one. It asks once, since a lost one doesn't matter.
func (c *Client) Here(ctx context.Context, who Presence) error {
	if c == nil {
		return nil
	}
	return c.post(ctx, "here", openapi.Online{
		Account: given(who.Account), Install: given(who.Install), Visitor: given(who.Visitor), Url: given(who.URL),
		UserAgent: given(who.UserAgent), Country: given(who.Country),
	}, nil)
}

// Person is someone by exactly one of their IDs.
type Person struct {
	Account, Email, Install, Visitor string
}

// Forget deletes everything duckfunnel knows about a person, and succeeds when it knows nothing. Like [Client.Send] it
// keeps trying until it is done, duckfunnel refuses ([Error]), or ctx ends: then ask again later.
func (c *Client) Forget(ctx context.Context, who Person) error {
	if c == nil {
		return nil
	}
	return c.settle(ctx, "forget", openapi.Forget{
		Account: given(who.Account), Email: given(who.Email), Install: given(who.Install), Visitor: given(who.Visitor),
	}, nil)
}

// settle posts until duckfunnel has taken it or refused it ([Error]), or ctx ends. It waits longer each time.
func (c *Client) settle(ctx context.Context, path string, body, into any) error {
	wait := firstWait
	for {
		err := c.post(ctx, path, body, into)
		var refused *Error
		if err == nil || errors.As(err, &refused) {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("duckfunnel: %w, after %w", ctx.Err(), err)
		case <-timer.C:
		}
		wait = min(wait*2, longestWait)
	}
}

// post asks once, and reads the answer into a value unless it is nil. An [Error] is final; any other may pass.
func (c *Client) post(ctx context.Context, path string, body, into any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return &Error{Status: http.StatusBadRequest, Reason: fmt.Sprintf("encode: %v", err)}
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, c.origin.JoinPath("v1", path).String(), bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("make the request: %w", err)
	}
	request.SetBasicAuth(c.id, c.secret)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("ask duckfunnel: %w", err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(response.Body, readBack))
	if err != nil {
		return fmt.Errorf("read the answer: %w", err)
	}
	if response.StatusCode == http.StatusOK || response.StatusCode == http.StatusNoContent {
		if into == nil {
			return nil
		}
		if err := json.Unmarshal(answer, into); err != nil {
			return fmt.Errorf("read the answer: %w", err)
		}
		return nil
	}
	reason := strings.TrimSpace(string(answer))
	var refusal openapi.Refusal
	if json.Unmarshal(answer, &refusal) == nil && refusal.Error != "" {
		reason = refusal.Error
	}
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= http.StatusInternalServerError {
		return fmt.Errorf("duckfunnel answered %d: %s", response.StatusCode, reason)
	}
	return &Error{Status: response.StatusCode, Reason: reason}
}

func (e Event) wire() openapi.NewEvent {
	wire := openapi.NewEvent{
		Id: e.ID, Name: e.Name, Account: given(e.Account), Email: given(e.Email), Install: given(e.Install),
		Visitor: given(e.Visitor), Url: given(e.URL), Referrer: given(e.Referrer), UserAgent: given(e.UserAgent),
		Country: given(e.Country), Currency: given(e.Currency), AppVersion: given(e.AppVersion),
	}
	if e.OS != "" {
		system := openapi.System(e.OS)
		wire.Os = &system
	}
	if !e.Time.IsZero() {
		at := e.Time.UTC().Format(time.RFC3339Nano)
		wire.Time = &at
	}
	if e.Currency != "" {
		amount := e.Amount
		wire.Amount = &amount
	}
	if len(e.Properties) > 0 {
		properties := e.Properties
		wire.Properties = &properties
	}
	return wire
}

func given(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// QueueOptions say how long a [Queue] lets events wait, and whom it tells what became of them.
type QueueOptions struct {
	// Waiting is how many events wait at most; more are dropped: 10000 when zero.
	Waiting int
	// Every is how long events wait for others to go with them: 5 seconds when zero.
	Every time.Duration
	// Report is told what became of every send: refused and dropped events, and events lost when the queue closed
	// first. duckfunnel keeps no log of what it refuses, so this is where to see it. Nothing is told when nil.
	Report func(Result, error)
}

// Queue sends events in the background, a batch at a time. Track never blocks.
type Queue struct {
	client  *Client
	options QueueOptions
	mu      sync.Mutex
	waiting []Event
	closed  bool
	wake    chan struct{}
	closing chan struct{}
	done    chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
}

// Queue starts sending in the background; [Queue.Close] stops it. A nil *Client makes a nil *Queue.
func (c *Client) Queue(options QueueOptions) *Queue {
	if c == nil {
		return nil
	}
	if options.Waiting <= 0 {
		options.Waiting = defaultWaiting
	}
	if options.Every <= 0 {
		options.Every = defaultEvery
	}
	ctx, cancel := context.WithCancel(context.Background())
	q := &Queue{
		client: c, options: options, wake: make(chan struct{}, 1), closing: make(chan struct{}),
		done: make(chan struct{}), ctx: ctx, cancel: cancel,
	}
	go q.run()
	return q
}

// Track adds an event to send soon. It reports false when the event is dropped: the queue is full or closed.
func (q *Queue) Track(event Event) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || len(q.waiting) >= q.options.Waiting {
		return false
	}
	q.waiting = append(q.waiting, event)
	if len(q.waiting) >= q.client.atOnce {
		select {
		case q.wake <- struct{}{}:
		default:
		}
	}
	return true
}

// Close sends what waits and stops, giving up when ctx ends: what is left then is lost, and told to Report.
func (q *Queue) Close(ctx context.Context) error {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		<-q.done
		return nil
	}
	q.closed = true
	q.mu.Unlock()
	close(q.closing)
	select {
	case <-q.done:
		return nil
	case <-ctx.Done():
		q.cancel()
		<-q.done
		return fmt.Errorf("duckfunnel: close: %w", ctx.Err())
	}
}

func (q *Queue) run() {
	defer close(q.done)
	defer q.cancel()
	ticker := time.NewTicker(q.options.Every)
	defer ticker.Stop()
	for {
		select {
		case <-q.wake:
		case <-ticker.C:
		case <-q.closing:
			for q.send() {
			}
			q.mu.Lock()
			lost := len(q.waiting)
			q.waiting = nil
			q.mu.Unlock()
			if lost > 0 && q.options.Report != nil {
				q.options.Report(Result{}, fmt.Errorf("duckfunnel: %d events lost: the queue closed first", lost))
			}
			return
		}
		for q.send() {
		}
	}
}

// send sends a batch of what waits, and reports whether more waits and may go now.
func (q *Queue) send() bool {
	q.mu.Lock()
	batch := q.waiting[:min(len(q.waiting), q.client.atOnce)]
	q.waiting = q.waiting[len(batch):]
	more := len(q.waiting) > 0
	q.mu.Unlock()
	if len(batch) == 0 {
		return false
	}
	result, err := q.client.Send(q.ctx, batch...)
	if q.options.Report != nil {
		q.options.Report(result, err)
	}
	return more && q.ctx.Err() == nil && !errors.Is(err, context.Canceled)
}
