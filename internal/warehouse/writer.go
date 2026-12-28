package warehouse

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/meoyawn/duckfunnel/internal/domain"
)

const (
	queueLength = 256
	batchEvents = 500
	batchWait   = 25 * time.Millisecond
)

// ErrBusy means the project's queue is full; the sender should try again.
var ErrBusy = errors.New("the project's queue is full")

// ErrClosed means the warehouse is shutting down.
var ErrClosed = errors.New("the project is closing")

// Stored counts what happened to a batch.
type Stored struct {
	Accepted  int `json:"accepted"`
	Duplicate int `json:"duplicate"`
}

// write is one request's change, waiting for the writer.
type write struct {
	events []Event
	change func(tx *sql.Tx) error
	stored Stored
	done   chan error
}

// Store commits events and returns once they are on disk; an event with a known ID is skipped.
func (w *Warehouse) Store(ctx context.Context, events []Event) (Stored, error) {
	request := &write{events: events, done: make(chan error, 1)}
	if err := w.submit(ctx, request); err != nil {
		return Stored{}, err
	}
	return request.stored, nil
}

// Change runs a transaction in line with the events.
func (w *Warehouse) change(ctx context.Context, change func(tx *sql.Tx) error) error {
	return w.submit(ctx, &write{change: change, done: make(chan error, 1)})
}

func (w *Warehouse) submit(ctx context.Context, request *write) error {
	select {
	case <-w.stopped:
		return ErrClosed
	default:
	}
	select {
	case w.queue <- request:
	default:
		return ErrBusy
	}
	select {
	case err := <-request.done:
		return err
	case <-w.stopped:
		return ErrClosed
	case <-ctx.Done():
		return fmt.Errorf("wait for the commit: %w", ctx.Err())
	}
}

// run is the only writer: it gathers requests for a moment and commits them together.
func (w *Warehouse) run(ctx context.Context) {
	defer close(w.stopped)
	for {
		select {
		case first := <-w.queue:
			w.commit(w.gather(first))
		case <-ctx.Done():
			w.drain()
			return
		}
	}
}

func (w *Warehouse) gather(first *write) []*write {
	batch, count := []*write{first}, len(first.events)
	timer := time.NewTimer(batchWait)
	defer timer.Stop()
	for count < batchEvents {
		select {
		case next := <-w.queue:
			batch, count = append(batch, next), count+len(next.events)
		case <-timer.C:
			return batch
		}
	}
	return batch
}

func (w *Warehouse) drain() {
	for {
		select {
		case request := <-w.queue:
			w.commit([]*write{request})
		default:
			return
		}
	}
}

func (w *Warehouse) commit(batch []*write) {
	// A commit outlives the request that asked for it: its batch is shared.
	ctx := context.Background()
	err := w.transact(ctx, func(tx *sql.Tx) error { return apply(ctx, tx, batch) })
	if err != nil && len(batch) > 1 {
		// One bad request must not fail its neighbours.
		for _, request := range batch {
			w.commit([]*write{request})
		}
		return
	}
	for _, request := range batch {
		request.done <- err
	}
}

func apply(ctx context.Context, tx *sql.Tx, batch []*write) error {
	for _, request := range batch {
		if request.change != nil {
			if err := request.change(tx); err != nil {
				return err
			}
			continue
		}
		stored, err := storeEvents(ctx, tx, request.events)
		if err != nil {
			return err
		}
		request.stored = stored
	}
	return nil
}

func storeEvents(ctx context.Context, tx *sql.Tx, events []Event) (Stored, error) {
	fresh, err := unknown(ctx, tx, events)
	if err != nil {
		return Stored{}, err
	}
	stored := Stored{Accepted: len(fresh), Duplicate: len(events) - len(fresh)}
	if len(fresh) == 0 {
		return stored, nil
	}
	people, err := loadDirectory(ctx, tx, fresh)
	if err != nil {
		return Stored{}, err
	}
	//nolint:gosec // Only placeholders are joined in.
	insert, err := tx.PrepareContext(ctx, `INSERT INTO events (
		id, "time", received, source, "name", person, install, visitor, path, channel, referrer,
		utm_source, utm_medium, utm_campaign, utm_term, utm_content, country, os, os_version, browser,
		device, app_version, amount, currency, properties
	) VALUES `+marks(1, eventColumns))
	if err != nil {
		return Stored{}, fmt.Errorf("prepare insert: %w", err)
	}
	defer insert.Close()
	for _, event := range fresh {
		person := people.resolve(event)
		if _, err := insert.ExecContext(ctx, eventRow(event, person)...); err != nil {
			return Stored{}, fmt.Errorf("insert event %s: %w", event.ID, err)
		}
	}
	return stored, people.save(ctx, tx)
}

// unknown drops the events already stored, and repeats within the batch.
func unknown(ctx context.Context, tx *sql.Tx, events []Event) ([]Event, error) {
	ids := make([]any, len(events))
	for i, event := range events {
		ids[i] = event.ID.String()
	}
	if len(ids) == 0 {
		return nil, nil
	}
	//nolint:gosec // Only placeholders are joined in.
	rows, err := tx.QueryContext(ctx,
		"SELECT id::VARCHAR FROM events WHERE id IN (SELECT v.id::UUID FROM (VALUES "+marks(len(ids), 1)+") AS v(id))",
		ids...)
	if err != nil {
		return nil, fmt.Errorf("find duplicates: %w", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan duplicate: %w", err)
		}
		seen[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read duplicates: %w", err)
	}
	fresh := make([]Event, 0, len(events))
	for _, event := range events {
		if id := event.ID.String(); !seen[id] {
			seen[id] = true
			fresh = append(fresh, event)
		}
	}
	return fresh, nil
}

const eventColumns = 25

func eventRow(event Event, person uuid.UUID) []any {
	var touch Touch
	if event.Touch != nil {
		touch = *event.Touch
	}
	var amount any
	if event.Amount != nil {
		amount = *event.Amount
	}
	return []any{
		event.ID.String(), event.Time.UTC(), event.Received.UTC(), event.Source, event.Name, person.String(),
		null(event.Install), null(event.Visitor), null(event.Path),
		null(touch.Channel), null(touch.Referrer), null(touch.Source), null(touch.Medium),
		null(touch.Campaign), null(touch.Term), null(touch.Content),
		null(event.Country), null(event.OS), null(event.OSVersion), null(event.Browser), null(event.Device),
		null(event.AppVersion), amount, null(event.Currency), null(event.Properties),
	}
}

// Alias is one identifier of a person.
type Alias struct {
	Kind  domain.AliasKind
	Value string
}

// Forget deletes everything about the person an identifier names.
func (w *Warehouse) Forget(ctx context.Context, alias Alias) error {
	err := w.change(ctx, func(tx *sql.Tx) error {
		steps := []string{
			`CREATE OR REPLACE TEMP TABLE gone AS
			 SELECT person FROM aliases WHERE kind = ? AND "value" = ?`,
			`INSERT INTO gone SELECT m.person FROM merges AS m JOIN gone AS g ON m.into_person = g.person`,
			`DELETE FROM events WHERE person IN (SELECT person FROM gone)`,
			`DELETE FROM aliases WHERE person IN (SELECT person FROM gone)`,
			`DELETE FROM people WHERE id IN (SELECT person FROM gone)`,
			`DELETE FROM merges WHERE person IN (SELECT person FROM gone)`,
			`DROP TABLE gone`,
		}
		for i, step := range steps {
			var args []any
			if i == 0 {
				args = []any{alias.Kind.String(), alias.Value}
			}
			if _, err := tx.ExecContext(ctx, step, args...); err != nil {
				return fmt.Errorf("forget: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return w.snapshots.drop()
}

// ForgetInstall deletes what one source sent about one install, the install's link to a person, and what only those
// events said about them, such as how they came.
func (w *Warehouse) ForgetInstall(ctx context.Context, source, install string) error {
	steps := []struct {
		query string
		args  []any
	}{
		{`CREATE OR REPLACE TEMP TABLE told AS
		  SELECT DISTINCT coalesce(m.into_person, e.person) AS person
		  FROM events AS e LEFT JOIN merges AS m ON m.person = e.person
		  WHERE e.install = ? AND e.source = ?`, []any{install, source}},
		{`DELETE FROM events WHERE install = ? AND source = ?`, []any{install, source}},
		// Other sources' events stay, as what the person did with an account, without the install.
		{`UPDATE events SET install = NULL WHERE install = ?`, []any{install}},
		{`DELETE FROM aliases WHERE kind = ? AND "value" = ?`, []any{domain.AliasInstall().String(), install}},
		{`DELETE FROM people WHERE id NOT IN (SELECT person FROM aliases)
		  AND id NOT IN (
		    SELECT coalesce(m.into_person, e.person) FROM events AS e LEFT JOIN merges AS m ON m.person = e.person
		  )`, nil},
		// The rest are who they would be, had those events never come: see observe.
		{`UPDATE people SET first_seen = k.first_seen, touched = k.first."time",
		    channel = k.first.channel, referrer = k.first.referrer, utm_source = k.first.utm_source,
		    utm_medium = k.first.utm_medium, utm_campaign = k.first.utm_campaign, utm_term = k.first.utm_term,
		    utm_content = k.first.utm_content, landing = k.first.path, country = k.country
		  FROM (
		    SELECT t.person, min(e."time") AS first_seen, arg_min(e.country, e.received) AS country,
		      arg_min(e, e."time") FILTER (e.channel IS NOT NULL) AS first
		    FROM events AS e
		    LEFT JOIN merges AS m ON m.person = e.person
		    JOIN told AS t ON t.person = coalesce(m.into_person, e.person)
		    GROUP BY t.person
		  ) AS k
		  WHERE people.id = k.person`, nil},
		{`DROP TABLE told`, nil},
	}
	err := w.change(ctx, func(tx *sql.Tx) error {
		for _, step := range steps {
			if _, err := tx.ExecContext(ctx, step.query, step.args...); err != nil {
				return fmt.Errorf("forget install: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return w.snapshots.drop()
}
