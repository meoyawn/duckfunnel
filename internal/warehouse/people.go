package warehouse

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
)

const maxTimeline = 200

// PersonEvent is one line of a person's timeline.
type PersonEvent struct {
	Time       string  `json:"time"`
	Person     string  `json:"person"`
	Source     string  `json:"source"`
	Name       string  `json:"name"`
	Path       *string `json:"path"`
	Channel    *string `json:"channel"`
	Country    *string `json:"country"`
	OS         *string `json:"os"`
	OSVersion  *string `json:"osVersion"`
	Browser    *string `json:"browser"`
	Device     *string `json:"device"`
	AppVersion *string `json:"appVersion"`
	Amount     *int64  `json:"amount"`
	Currency   *string `json:"currency"`
}

// Person is one person and what they did.
type Person struct {
	ID         string        `json:"id"`
	HasAccount bool          `json:"hasAccount"`
	Hidden     bool          `json:"hidden"`
	FirstSeen  string        `json:"firstSeen"`
	Channel    *string       `json:"channel"`
	Source     *string       `json:"source"`
	Campaign   *string       `json:"campaign"`
	Referrer   *string       `json:"referrer"`
	Landing    *string       `json:"landing"`
	Country    *string       `json:"country"`
	Visitors   int           `json:"visitors"`
	Installs   int           `json:"installs"`
	Events     []PersonEvent `json:"events"`
}

const timelineColumns = `
	strftime("time", '%Y-%m-%dT%H:%M:%SZ'), person::VARCHAR, source, "name", path, channel, country, os, os_version,
	browser, device, app_version, amount, currency`

func scanTimeline(rows *sql.Rows, each *PersonEvent) error {
	return rows.Scan(&each.Time, &each.Person, &each.Source, &each.Name, &each.Path, &each.Channel,
		&each.Country, &each.OS, &each.OSVersion, &each.Browser, &each.Device, &each.AppVersion,
		&each.Amount, &each.Currency)
}

// Recent lists the latest events.
func (w *Warehouse) Recent(ctx context.Context, limit int) ([]PersonEvent, error) {
	found, err := collect(ctx, w.db, `SELECT `+timelineColumns+`
		FROM activity ORDER BY "time" DESC LIMIT ?`, []any{limit}, scanTimeline)
	if err != nil {
		return nil, fmt.Errorf("recent events: %w", err)
	}
	return found, nil
}

// FindPerson finds the person an identifier names; nil when nobody has it.
func (w *Warehouse) FindPerson(ctx context.Context, alias Alias) (*uuid.UUID, error) {
	found, err := collect(ctx, w.db, `SELECT person::VARCHAR FROM aliases WHERE kind = ? AND "value" = ?`,
		[]any{alias.Kind.String(), alias.Value}, func(rows *sql.Rows, each *string) error { return rows.Scan(each) })
	if err != nil {
		return nil, fmt.Errorf("find person: %w", err)
	}
	if len(found) == 0 {
		return nil, nil
	}
	id, err := uuid.Parse(found[0])
	if err != nil {
		return nil, fmt.Errorf("person id %q: %w", found[0], err)
	}
	return &id, nil
}

// FoundPerson is whom an identifier names.
type FoundPerson struct {
	ID     uuid.UUID
	Hidden bool
}

// FindPeople finds whom identifiers name; those that nobody has are left out.
func (w *Warehouse) FindPeople(ctx context.Context, names []Alias) (map[Alias]FoundPerson, error) {
	found := make(map[Alias]FoundPerson, len(names))
	if len(names) == 0 {
		return found, nil
	}
	const columns = 2
	args := make([]any, 0, len(names)*columns)
	values := map[[columns]string]Alias{}
	for _, name := range names {
		args = append(args, name.Kind.String(), name.Value)
		values[[columns]string{name.Kind.String(), name.Value}] = name
	}
	type row struct {
		kind, value, id string
		hidden          bool
	}
	rows, err := collect(ctx, w.db, `
		SELECT a.kind, a."value", p.id::VARCHAR, p.hidden
		FROM aliases AS a
		JOIN (VALUES `+marks(len(names), columns)+`) AS v(kind, "value") ON a.kind = v.kind AND a."value" = v."value"
		JOIN people AS p ON p.id = a.person`, args, func(rows *sql.Rows, each *row) error {
		return rows.Scan(&each.kind, &each.value, &each.id, &each.hidden)
	})
	if err != nil {
		return nil, fmt.Errorf("find %d people: %w", len(names), err)
	}
	for _, each := range rows {
		id, err := uuid.Parse(each.id)
		if err != nil {
			return nil, fmt.Errorf("person id %q: %w", each.id, err)
		}
		found[values[[columns]string{each.kind, each.value}]] = FoundPerson{id, each.hidden}
	}
	return found, nil
}

// Person reads one person, or whoever they were merged into; nil when there is none.
func (w *Warehouse) Person(ctx context.Context, id uuid.UUID) (*Person, error) {
	found, err := collect(ctx, w.db, `
		SELECT p.id::VARCHAR, p.account IS NOT NULL, p.hidden, strftime(p.first_seen, '%Y-%m-%dT%H:%M:%SZ'),
		  p.channel, p.utm_source, p.utm_campaign, p.referrer, p.landing, p.country,
		  (SELECT count(*) FROM aliases AS a WHERE a.person = p.id AND a.kind = 'visitor'),
		  (SELECT count(*) FROM aliases AS a WHERE a.person = p.id AND a.kind = 'install')
		FROM origins AS p
		WHERE p.id = coalesce((SELECT m.into_person FROM merges AS m WHERE m.person = ?::UUID), ?::UUID)`,
		[]any{id.String(), id.String()}, func(rows *sql.Rows, each *Person) error {
			return rows.Scan(&each.ID, &each.HasAccount, &each.Hidden, &each.FirstSeen, &each.Channel, &each.Source,
				&each.Campaign, &each.Referrer, &each.Landing, &each.Country, &each.Visitors, &each.Installs)
		})
	if err != nil {
		return nil, fmt.Errorf("person %s: %w", id, err)
	}
	if len(found) == 0 {
		return nil, nil
	}
	one := &found[0]
	// A hidden person is out of the reports, not out of their own page.
	one.Events, err = collect(ctx, w.db, `
		SELECT `+timelineColumns+` FROM (
		  SELECT e.* EXCLUDE (person), coalesce(m.into_person, e.person) AS person
		  FROM events AS e LEFT JOIN merges AS m ON m.person = e.person
		) WHERE person = ?::UUID ORDER BY "time" DESC LIMIT ?`, []any{one.ID, maxTimeline}, scanTimeline)
	if err != nil {
		return nil, fmt.Errorf("timeline of %s: %w", id, err)
	}
	return one, nil
}

// Hide takes a person out of the reports, or puts them back.
func (w *Warehouse) Hide(ctx context.Context, id uuid.UUID, hidden bool) error {
	return w.change(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `
			UPDATE people SET hidden = ?
			WHERE id = coalesce((SELECT m.into_person FROM merges AS m WHERE m.person = ?::UUID), ?::UUID)`,
			hidden, id.String(), id.String())
		if err != nil {
			return fmt.Errorf("hide person %s: %w", id, err)
		}
		return nil
	})
}
