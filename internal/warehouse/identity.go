package warehouse

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/meoyawn/duckfunnel/internal/domain"
)

// person is who an event is about, as the directory knows them.
type person struct {
	id        uuid.UUID
	account   string
	firstSeen time.Time
	touched   time.Time
	touch     Touch
	landing   string
	country   string
	hidden    bool
	added     bool
	changed   bool
}

// directory holds the people a batch of events is about, and what the batch taught about them.
type directory struct {
	people  map[uuid.UUID]*person
	aliases map[Alias]uuid.UUID
	learned map[Alias]time.Time
	merged  map[uuid.UUID]uuid.UUID
	// order keeps merges in the order they happened, so chains stay short.
	order []uuid.UUID
}

// names lists an event's identifiers, the most telling first.
func names(event Event) []Alias {
	all := []Alias{
		{domain.AliasAccount(), event.Account},
		{domain.AliasEmail(), event.Email},
		{domain.AliasInstall(), event.Install},
		{domain.AliasVisitor(), event.Visitor},
	}
	given := all[:0]
	for _, alias := range all {
		if alias.Value != "" {
			given = append(given, alias)
		}
	}
	return given
}

func loadDirectory(ctx context.Context, tx *sql.Tx, events []Event) (*directory, error) {
	d := &directory{
		people: map[uuid.UUID]*person{}, aliases: map[Alias]uuid.UUID{},
		learned: map[Alias]time.Time{}, merged: map[uuid.UUID]uuid.UUID{},
	}
	wanted := map[Alias]bool{}
	var args []any
	for _, event := range events {
		for _, alias := range names(event) {
			if !wanted[alias] {
				wanted[alias] = true
				args = append(args, alias.Kind.String(), alias.Value)
			}
		}
	}
	if len(args) == 0 {
		return d, nil
	}
	const aliasColumns = 2
	//nolint:gosec // Only placeholders are joined in.
	rows, err := tx.QueryContext(ctx, `
		SELECT a.kind, a."value", p.id::VARCHAR, coalesce(p.account, ''), p.first_seen, p.touched,
		  coalesce(p.channel, ''), coalesce(p.referrer, ''), coalesce(p.utm_source, ''), coalesce(p.utm_medium, ''),
		  coalesce(p.utm_campaign, ''), coalesce(p.utm_term, ''), coalesce(p.utm_content, ''),
		  coalesce(p.landing, ''), coalesce(p.country, ''), p.hidden
		FROM aliases AS a
		JOIN (VALUES `+marks(len(wanted), aliasColumns)+`) AS v(kind, "value") ON a.kind = v.kind AND a."value" = v."value"
		JOIN people AS p ON p.id = a.person`, args...)
	if err != nil {
		return nil, fmt.Errorf("load people: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := d.scan(rows); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read people: %w", err)
	}
	return d, nil
}

func (d *directory) scan(rows *sql.Rows) error {
	var kind, value, id string
	var touched sql.NullTime
	found := &person{}
	if err := rows.Scan(&kind, &value, &id, &found.account, &found.firstSeen, &touched,
		&found.touch.Channel, &found.touch.Referrer, &found.touch.Source, &found.touch.Medium,
		&found.touch.Campaign, &found.touch.Term, &found.touch.Content, &found.landing, &found.country,
		&found.hidden); err != nil {
		return fmt.Errorf("scan person: %w", err)
	}
	aliasKind, err := domain.NewAliasKindFromValue(kind)
	if err != nil {
		return err
	}
	found.id, err = uuid.Parse(id)
	if err != nil {
		return fmt.Errorf("person id %q: %w", id, err)
	}
	found.touched = touched.Time
	if known, ok := d.people[found.id]; ok {
		found = known
	}
	d.people[found.id] = found
	d.aliases[Alias{aliasKind, value}] = found.id
	return nil
}

// resolve says who an event is about, and learns from it.
//
// Identifiers seen together name one person, so their people merge. Two people who both have an account never
// merge: the weaker identifier moves to the account it was last seen with, as when two people share a phone.
func (d *directory) resolve(event Event) uuid.UUID {
	given := names(event)
	target := d.target(event, given)
	if event.Account != "" && target.account == "" {
		target.account, target.changed = event.Account, true
	}
	for _, alias := range given {
		holder := d.find(alias)
		switch {
		case holder == nil:
			d.learn(alias, target, event.Received)
		case holder == target:
		case holder.account != "" && target.account != "":
			d.learn(alias, target, event.Received)
		default:
			d.merge(holder, target)
		}
	}
	target.observe(event)
	if event.Hide && !target.hidden {
		target.hidden, target.changed = true, true
	}
	return target.id
}

// target is the person an event belongs to: the one its strongest known identifier names, or a new one.
func (d *directory) target(event Event, given []Alias) *person {
	for _, alias := range given {
		holder := d.find(alias)
		if holder == nil {
			continue
		}
		if event.Account != "" && holder.account != "" && holder.account != event.Account {
			continue
		}
		return holder
	}
	added := &person{id: uuid.New(), account: event.Account, firstSeen: event.Time, added: true}
	d.people[added.id] = added
	return added
}

func (d *directory) find(alias Alias) *person {
	id, ok := d.aliases[alias]
	if !ok {
		return nil
	}
	return d.people[id]
}

func (d *directory) learn(alias Alias, owner *person, at time.Time) {
	d.aliases[alias] = owner.id
	d.learned[alias] = at
}

// merge folds one person into another, which keeps the account and the earliest first visit of the two.
func (d *directory) merge(from, into *person) {
	if into.account == "" {
		into.account = from.account
	}
	if from.firstSeen.Before(into.firstSeen) {
		into.firstSeen = from.firstSeen
	}
	if !from.touched.IsZero() && (into.touched.IsZero() || from.touched.Before(into.touched)) {
		into.touched, into.touch, into.landing = from.touched, from.touch, from.landing
	}
	if into.country == "" {
		into.country = from.country
	}
	// Someone hidden from the reports stays hidden with everything they turn out to be.
	into.hidden = into.hidden || from.hidden
	into.changed = true
	for alias, id := range d.aliases {
		if id == from.id {
			d.aliases[alias] = into.id
		}
	}
	d.merged[from.id] = into.id
	d.order = append(d.order, from.id)
	delete(d.people, from.id)
}

func (p *person) observe(event Event) {
	if event.Time.Before(p.firstSeen) {
		p.firstSeen, p.changed = event.Time, true
	}
	if p.country == "" && event.Country != "" {
		p.country, p.changed = event.Country, true
	}
	if event.Touch != nil && (p.touched.IsZero() || event.Time.Before(p.touched)) {
		p.touched, p.touch, p.landing, p.changed = event.Time, *event.Touch, event.Path, true
	}
}

func (d *directory) save(ctx context.Context, tx *sql.Tx) error {
	for _, id := range d.order {
		if err := saveMerge(ctx, tx, id, d.merged[id]); err != nil {
			return err
		}
	}
	for _, each := range d.people {
		if err := each.save(ctx, tx); err != nil {
			return err
		}
	}
	for alias, at := range d.learned {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO aliases VALUES (?, ?, ?, ?) ON CONFLICT (kind, "value") DO UPDATE SET person = excluded.person`,
			alias.Kind.String(), alias.Value, d.aliases[alias].String(), at.UTC())
		if err != nil {
			return fmt.Errorf("save alias: %w", err)
		}
	}
	return nil
}

func saveMerge(ctx context.Context, tx *sql.Tx, from, into uuid.UUID) error {
	changes := []struct {
		query string
		args  []any
	}{
		{"UPDATE merges SET into_person = ? WHERE into_person = ?", []any{into.String(), from.String()}},
		{"INSERT INTO merges VALUES (?, ?)", []any{from.String(), into.String()}},
		{"UPDATE aliases SET person = ? WHERE person = ?", []any{into.String(), from.String()}},
		{"DELETE FROM people WHERE id = ?", []any{from.String()}},
	}
	for _, change := range changes {
		if _, err := tx.ExecContext(ctx, change.query, change.args...); err != nil {
			return fmt.Errorf("merge %s into %s: %w", from, into, err)
		}
	}
	return nil
}

func (p *person) save(ctx context.Context, tx *sql.Tx) error {
	if !p.added && !p.changed {
		return nil
	}
	values := []any{
		null(p.account), p.firstSeen.UTC(), nullTime(p.touched),
		null(p.touch.Channel), null(p.touch.Referrer), null(p.touch.Source), null(p.touch.Medium),
		null(p.touch.Campaign), null(p.touch.Term), null(p.touch.Content), null(p.landing), null(p.country),
		p.hidden,
	}
	query := `UPDATE people SET account = ?, first_seen = ?, touched = ?, channel = ?, referrer = ?, utm_source = ?,
		utm_medium = ?, utm_campaign = ?, utm_term = ?, utm_content = ?, landing = ?, country = ?, hidden = ?
		WHERE id = ?`
	if p.added {
		query = `INSERT INTO people (account, first_seen, touched, channel, referrer, utm_source, utm_medium,
			utm_campaign, utm_term, utm_content, landing, country, hidden, id) VALUES ` + marks(1, len(values)+1)
	}
	if _, err := tx.ExecContext(ctx, query, append(values, p.id.String())...); err != nil {
		return fmt.Errorf("save person %s: %w", p.id, err)
	}
	return nil
}
