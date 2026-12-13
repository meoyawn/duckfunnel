package control

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/meoyawn/duckfunnel/internal/domain"
)

// ErrLastOwner means the project would be left without an owner.
var ErrLastOwner = errors.New("the project needs an owner")

// ErrTaken means a name is already used.
var ErrTaken = errors.New("the name is already used")

var clientName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// Project is the one product whose events this installation keeps.
type Project struct {
	ID     string
	Name   string
	Config domain.Config
	// Logo tells the project's logo from the one before; empty when it has none.
	Logo     string
	emailKey []byte
}

// HashEmail is the only form an address is kept in: a hash nobody can make without the project's key.
func (p *Project) HashEmail(email string) string {
	mac := hmac.New(sha256.New, p.emailKey)
	// A hash never returns an error.
	_, _ = mac.Write([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(mac.Sum(nil))
}

// ensureProject creates the single project row on a fresh installation.
func (s *Store) ensureProject(ctx context.Context) error {
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM projects").Scan(&count); err != nil {
		return fmt.Errorf("check project: %w", err)
	}
	if count > 0 {
		return nil
	}
	emailKey := make([]byte, secretBytes)
	// crypto/rand never returns an error.
	_, _ = rand.Read(emailKey)
	config, err := json.Marshal(domain.DefaultConfig())
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	_, err = s.db.ExecContext(ctx, "INSERT OR IGNORE INTO projects VALUES (?, ?, ?, ?, ?, ?)",
		newID(), "default", "duckfunnel", string(config), emailKey, s.now().Unix())
	if err != nil {
		return fmt.Errorf("create project: %w", err)
	}
	return nil
}

func projectName(name string) (string, error) {
	const longest = 60
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > longest || strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("project name %q must be 1 to %d characters on one line", name, longest)
	}
	return name, nil
}

func taken(err error, name string) error {
	if strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return fmt.Errorf("%q: %w", name, ErrTaken)
	}
	return err
}

const (
	projectColumns = "p.id, p.name, p.config, p.email_key, coalesce(l.version, '')"
	projectTables  = "projects AS p LEFT JOIN logos AS l ON l.project_id IS p.id"
	selectProject  = "SELECT " + projectColumns + " FROM " + projectTables + " ORDER BY p.created LIMIT 1"
)

func scanProject(row scanner, project *Project, more ...any) error {
	var config string
	columns := []any{&project.ID, &project.Name, &config, &project.emailKey, &project.Logo}
	if err := row.Scan(append(columns, more...)...); err != nil {
		return err
	}
	return json.Unmarshal([]byte(config), &project.Config)
}

// Project reads the installation's project.
func (s *Store) Project(ctx context.Context) (*Project, error) {
	project := &Project{}
	if err := scanProject(s.db.QueryRowContext(ctx, selectProject), project); err != nil {
		return nil, missing(err)
	}
	return project, nil
}

func (s *Store) projectID(ctx context.Context) (string, error) {
	var id string
	if err := s.db.QueryRowContext(ctx, "SELECT id FROM projects ORDER BY created LIMIT 1").Scan(&id); err != nil {
		return "", missing(err)
	}
	return id, nil
}

// SaveConfig replaces what the project's reports mean.
func (s *Store) SaveConfig(ctx context.Context, config domain.Config) error {
	if err := config.Validate(); err != nil {
		return err
	}
	text, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	id, err := s.projectID(ctx)
	if err != nil {
		return err
	}
	return affected(s.db.ExecContext(ctx, "UPDATE projects SET config = ? WHERE id IS ?", string(text), id))
}

// Rename changes what the project is called.
func (s *Store) Rename(ctx context.Context, name string) error {
	name, err := projectName(name)
	if err != nil {
		return err
	}
	id, err := s.projectID(ctx)
	if err != nil {
		return err
	}
	return affected(s.db.ExecContext(ctx, "UPDATE projects SET name = ? WHERE id IS ?", name, id))
}

// Logo reads the project's logo.
func (s *Store) Logo(ctx context.Context) (string, error) {
	id, err := s.projectID(ctx)
	if err != nil {
		return "", err
	}
	var svg string
	err = s.db.QueryRowContext(ctx, "SELECT svg FROM logos WHERE project_id IS ?", id).Scan(&svg)
	return svg, missing(err)
}

// SaveLogo replaces the project's logo.
func (s *Store) SaveLogo(ctx context.Context, logo domain.Logo) error {
	id, err := s.projectID(ctx)
	if err != nil {
		return err
	}
	const versionBytes = 8
	version := hex.EncodeToString(digest(logo.String())[:versionBytes])
	return affected(s.db.ExecContext(ctx, `
		INSERT INTO logos VALUES (?, ?, ?)
		ON CONFLICT (project_id) DO UPDATE SET svg = excluded.svg, version = excluded.version`,
		id, logo.String(), version))
}

// RemoveLogo takes the project's logo away.
func (s *Store) RemoveLogo(ctx context.Context) error {
	id, err := s.projectID(ctx)
	if err != nil {
		return err
	}
	return affected(s.db.ExecContext(ctx, "DELETE FROM logos WHERE project_id IS ?", id))
}

// Membership is the project and what a user may do in it.
type Membership struct {
	Project Project
	Role    domain.Role
}

// Membership reads the user's membership in the project; ErrNotFound when they are not on the team.
func (s *Store) Membership(ctx context.Context, userID string) (*Membership, error) {
	found := &Membership{}
	var role string
	row := s.db.QueryRowContext(ctx, "SELECT "+projectColumns+", m.role FROM "+projectTables+
		" JOIN members AS m ON m.project_id IS p.id WHERE m.user_id IS ? ORDER BY p.created LIMIT 1", userID)
	if err := scanProject(row, &found.Project, &role); err != nil {
		return nil, missing(err)
	}
	var err error
	found.Role, err = domain.NewRoleFromValue(role)
	return found, err
}

// Member is a user on the team.
type Member struct {
	UserID string
	Name   string
	Role   domain.Role
	Joined time.Time
}

// Members lists the team.
func (s *Store) Members(ctx context.Context) ([]Member, error) {
	id, err := s.projectID(ctx)
	if err != nil {
		return nil, err
	}
	return list(ctx, s.db, `
		SELECT u.id, u.name, m.role, m.created FROM members AS m JOIN users AS u ON u.id IS m.user_id
		WHERE m.project_id IS ? ORDER BY m.created`, []any{id},
		func(rows *sql.Rows, each *Member) error {
			var role string
			var joined int64
			if err := rows.Scan(&each.UserID, &each.Name, &role, &joined); err != nil {
				return err
			}
			each.Joined = time.Unix(joined, 0).UTC()
			var err error
			each.Role, err = domain.NewRoleFromValue(role)
			return err
		})
}

// SetRole changes what a member may do.
func (s *Store) SetRole(ctx context.Context, userID string, role domain.Role) error {
	id, err := s.projectID(ctx)
	if err != nil {
		return err
	}
	return s.transact(ctx, func(tx *sql.Tx) error {
		err := affected(tx.ExecContext(ctx, "UPDATE members SET role = ? WHERE project_id IS ? AND user_id IS ?",
			role.String(), id, userID))
		if err != nil {
			return err
		}
		return ownerLeft(ctx, tx, id)
	})
}

// RemoveMember takes a user off the team.
func (s *Store) RemoveMember(ctx context.Context, userID string) error {
	id, err := s.projectID(ctx)
	if err != nil {
		return err
	}
	return s.transact(ctx, func(tx *sql.Tx) error {
		err := affected(tx.ExecContext(ctx, "DELETE FROM members WHERE project_id IS ? AND user_id IS ?",
			id, userID))
		if err != nil {
			return err
		}
		return ownerLeft(ctx, tx, id)
	})
}

func ownerLeft(ctx context.Context, tx *sql.Tx, projectID string) error {
	var owners int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE project_id IS ? AND role IS ?",
		projectID, domain.RoleOwner().String()).Scan(&owners)
	if err != nil {
		return fmt.Errorf("count owners: %w", err)
	}
	if owners == 0 {
		return ErrLastOwner
	}
	return nil
}

// Client is something that sends events: a website, an app, a backend.
type Client struct {
	ID   string
	Name string
	Kind domain.ClientKind
	// Events are the only ones a public client may send.
	Events  []string
	Created time.Time
	Revoked bool
	Used    *time.Time
	secret  []byte
}

// NewClient makes a client and returns its secret, which is not kept.
func (s *Store) NewClient(
	ctx context.Context, name string, kind domain.ClientKind, events []string,
) (*Client, string, error) {
	if !clientName.MatchString(name) {
		return nil, "", fmt.Errorf("client name %q must be lowercase letters, digits and dashes, 32 at most", name)
	}
	if err := validAllowed(kind, events); err != nil {
		return nil, "", err
	}
	projectID, err := s.projectID(ctx)
	if err != nil {
		return nil, "", err
	}
	text, err := json.Marshal(events)
	if err != nil {
		return nil, "", fmt.Errorf("encode events: %w", err)
	}
	secret, now := newSecret("dfk_"), s.now()
	client := &Client{
		ID: name, Name: name, Kind: kind, Events: events,
		Created: now.UTC(), secret: digest(secret),
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO clients VALUES (?, ?, ?, ?, ?, ?, ?, NULL, NULL)",
		client.ID, projectID, name, kind.String(), client.secret, string(text), now.Unix())
	if err != nil {
		return nil, "", taken(err, name)
	}
	return client, secret, nil
}

func validAllowed(kind domain.ClientKind, events []string) error {
	if kind == domain.ClientPublic() && len(events) == 0 {
		return fmt.Errorf("events %v: a public client needs a list of the events it may send", events)
	}
	for _, name := range events {
		if !domain.ValidEventName(name) {
			return fmt.Errorf("event %q must be snake_case, 64 characters at most", name)
		}
	}
	return nil
}

// RotateClient gives a client a new secret; the old one stops working.
func (s *Store) RotateClient(ctx context.Context, id string) (string, error) {
	secret := newSecret("dfk_")
	err := affected(s.db.ExecContext(ctx,
		"UPDATE clients SET secret = ?, revoked = NULL WHERE id IS ?", digest(secret), id))
	if err != nil {
		return "", err
	}
	return secret, nil
}

// SetClientEvents replaces the events a client may send.
func (s *Store) SetClientEvents(ctx context.Context, client *Client, events []string) error {
	if err := validAllowed(client.Kind, events); err != nil {
		return err
	}
	text, err := json.Marshal(events)
	if err != nil {
		return fmt.Errorf("encode events: %w", err)
	}
	return affected(s.db.ExecContext(ctx, "UPDATE clients SET events = ? WHERE id IS ?", string(text), client.ID))
}

// RevokeClient stops a client's events.
func (s *Store) RevokeClient(ctx context.Context, id string) error {
	return affected(s.db.ExecContext(ctx, "UPDATE clients SET revoked = ? WHERE id IS ?",
		s.now().Unix(), id))
}

const clientColumns = "SELECT id, name, kind, secret, events, created, revoked, used FROM clients "

func scanClient(row scanner, client *Client) error {
	var kind, events string
	var created int64
	var revoked, used sql.NullInt64
	err := row.Scan(&client.ID, &client.Name, &kind, &client.secret, &events, &created, &revoked, &used)
	if err != nil {
		return err
	}
	client.Created, client.Revoked = time.Unix(created, 0).UTC(), revoked.Valid
	if used.Valid {
		at := time.Unix(used.Int64, 0).UTC()
		client.Used = &at
	}
	if err := json.Unmarshal([]byte(events), &client.Events); err != nil {
		return fmt.Errorf("events of client %s: %w", client.ID, err)
	}
	client.Kind, err = domain.NewClientKindFromValue(kind)
	return err
}

// Clients lists every client.
func (s *Store) Clients(ctx context.Context) ([]Client, error) {
	return list(ctx, s.db, clientColumns+"ORDER BY created", nil,
		func(rows *sql.Rows, each *Client) error { return scanClient(rows, each) })
}

// Client reads one client.
func (s *Store) Client(ctx context.Context, id string) (*Client, error) {
	client := &Client{}
	row := s.db.QueryRowContext(ctx, clientColumns+"WHERE id IS ?", id)
	if err := scanClient(row, client); err != nil {
		return nil, missing(err)
	}
	return client, nil
}

// Proves says whether a secret is the client's.
func (c *Client) Proves(secret string) bool {
	return !c.Revoked && subtle.ConstantTimeCompare(c.secret, digest(secret)) == 1
}

// UseClient records that a client sent something.
func (s *Store) UseClient(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE clients SET used = ? WHERE id IS ?", s.now().Unix(), id); err != nil {
		return fmt.Errorf("record use of client %s: %w", id, err)
	}
	return nil
}
