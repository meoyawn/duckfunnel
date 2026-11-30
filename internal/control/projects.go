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

	"github.com/google/uuid"
	"github.com/meoyawn/duckfunnel/internal/domain"
)

// ErrLastOwner means a project would be left without an owner.
var ErrLastOwner = errors.New("the project needs an owner")

// ErrTaken means a name is already used.
var ErrTaken = errors.New("the name is already used")

var slugPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

var clientName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// Project is one product whose events are kept together.
type Project struct {
	ID     string
	Slug   string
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

// NewProject makes a project; the owner may be empty when an invite will bring one.
func (s *Store) NewProject(ctx context.Context, slug, name, ownerID string) (*Project, error) {
	if !slugPattern.MatchString(slug) {
		return nil, fmt.Errorf("project slug %q must be lowercase letters, digits and dashes, 40 at most", slug)
	}
	// A project is found by its ID or its slug, so a slug must not look like an ID.
	if _, err := uuid.Parse(slug); err == nil {
		return nil, fmt.Errorf("project slug %q looks like an ID", slug)
	}
	name, err := projectName(name)
	if err != nil {
		return nil, err
	}
	project := &Project{
		ID: newID(), Slug: slug, Name: name, Config: domain.DefaultConfig(),
		emailKey: make([]byte, secretBytes),
	}
	// crypto/rand never returns an error.
	_, _ = rand.Read(project.emailKey)
	config, err := json.Marshal(project.Config)
	if err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	now := s.now().Unix()
	err = s.transact(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "INSERT INTO projects VALUES (?, ?, ?, ?, ?, ?)",
			project.ID, slug, project.Name, string(config), project.emailKey, now)
		if err != nil {
			return taken(err, slug)
		}
		if ownerID == "" {
			return nil
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO members VALUES (?, ?, ?, ?)",
			project.ID, ownerID, domain.RoleOwner().String(), now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return project, nil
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
	projectColumns = "p.id, p.slug, p.name, p.config, p.email_key, coalesce(l.version, '')"
	projectTables  = "projects AS p LEFT JOIN logos AS l ON l.project_id IS p.id"
	selectProject  = "SELECT " + projectColumns + " FROM " + projectTables + " "
)

// scanProject reads a project's columns, and whatever is selected after them.
func scanProject(row scanner, project *Project, more ...any) error {
	var config string
	columns := []any{&project.ID, &project.Slug, &project.Name, &config, &project.emailKey, &project.Logo}
	if err := row.Scan(append(columns, more...)...); err != nil {
		return err
	}
	return json.Unmarshal([]byte(config), &project.Config)
}

// Projects lists every project.
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	return list(ctx, s.db, selectProject+"ORDER BY p.created", nil,
		func(rows *sql.Rows, each *Project) error { return scanProject(rows, each) })
}

// Project reads a project by ID or slug.
func (s *Store) Project(ctx context.Context, key string) (*Project, error) {
	project := &Project{}
	row := s.db.QueryRowContext(ctx, selectProject+"WHERE p.id IS ? OR p.slug IS ?", key, key)
	if err := scanProject(row, project); err != nil {
		return nil, missing(err)
	}
	return project, nil
}

// SaveConfig replaces what the project's reports mean.
func (s *Store) SaveConfig(ctx context.Context, projectID string, config domain.Config) error {
	if err := config.Validate(); err != nil {
		return err
	}
	text, err := json.Marshal(config)
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	return affected(s.db.ExecContext(ctx, "UPDATE projects SET config = ? WHERE id IS ?", string(text), projectID))
}

// Rename changes what the project is called; its slug and ID stay.
func (s *Store) Rename(ctx context.Context, projectID, name string) error {
	name, err := projectName(name)
	if err != nil {
		return err
	}
	return affected(s.db.ExecContext(ctx, "UPDATE projects SET name = ? WHERE id IS ?", name, projectID))
}

// Logo reads a project's logo.
func (s *Store) Logo(ctx context.Context, projectID string) (string, error) {
	var svg string
	err := s.db.QueryRowContext(ctx, "SELECT svg FROM logos WHERE project_id IS ?", projectID).Scan(&svg)
	return svg, missing(err)
}

// SaveLogo replaces a project's logo.
func (s *Store) SaveLogo(ctx context.Context, projectID string, logo domain.Logo) error {
	const versionBytes = 8
	version := hex.EncodeToString(digest(logo.String())[:versionBytes])
	return affected(s.db.ExecContext(ctx, `
		INSERT INTO logos VALUES (?, ?, ?)
		ON CONFLICT (project_id) DO UPDATE SET svg = excluded.svg, version = excluded.version`,
		projectID, logo.String(), version))
}

// RemoveLogo takes a project's logo away.
func (s *Store) RemoveLogo(ctx context.Context, projectID string) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM logos WHERE project_id IS ?", projectID))
}

// Membership is a project and what a user may do in it.
type Membership struct {
	Project Project
	Role    domain.Role
}

// Memberships lists a user's projects.
func (s *Store) Memberships(ctx context.Context, userID string) ([]Membership, error) {
	return list(ctx, s.db, "SELECT "+projectColumns+", m.role FROM "+projectTables+
		" JOIN members AS m ON m.project_id IS p.id WHERE m.user_id IS ? ORDER BY p.created", []any{userID},
		func(rows *sql.Rows, each *Membership) error {
			var role string
			if err := scanProject(rows, &each.Project, &role); err != nil {
				return err
			}
			var err error
			each.Role, err = domain.NewRoleFromValue(role)
			return err
		})
}

// Member is a user in a project.
type Member struct {
	UserID string
	Name   string
	Role   domain.Role
	Joined time.Time
}

// Members lists a project's team.
func (s *Store) Members(ctx context.Context, projectID string) ([]Member, error) {
	return list(ctx, s.db, `
		SELECT u.id, u.name, m.role, m.created FROM members AS m JOIN users AS u ON u.id IS m.user_id
		WHERE m.project_id IS ? ORDER BY m.created`, []any{projectID},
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
func (s *Store) SetRole(ctx context.Context, projectID, userID string, role domain.Role) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		err := affected(tx.ExecContext(ctx, "UPDATE members SET role = ? WHERE project_id IS ? AND user_id IS ?",
			role.String(), projectID, userID))
		if err != nil {
			return err
		}
		return ownerLeft(ctx, tx, projectID)
	})
}

// RemoveMember takes a user out of a project.
func (s *Store) RemoveMember(ctx context.Context, projectID, userID string) error {
	return s.transact(ctx, func(tx *sql.Tx) error {
		err := affected(tx.ExecContext(ctx, "DELETE FROM members WHERE project_id IS ? AND user_id IS ?",
			projectID, userID))
		if err != nil {
			return err
		}
		return ownerLeft(ctx, tx, projectID)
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

// clientSeparator is in neither a project's ID nor a client's name.
const clientSeparator = "."

// ClientProject reads the project out of a client's ID, so an event finds its database by the ID alone.
func ClientProject(clientID string) (string, bool) {
	project, name, ok := strings.Cut(clientID, clientSeparator)
	return project, ok && clientName.MatchString(name) && uuid.Validate(project) == nil
}

// Client is something that sends events: a website, an app, a backend. Its ID is its project's and its name.
type Client struct {
	ID        string
	ProjectID string
	Name      string
	Kind      domain.ClientKind
	// Events are the only ones a public client may send.
	Events  []string
	Created time.Time
	Revoked bool
	Used    *time.Time
	secret  []byte
}

// NewClient makes a client and returns its secret, which is not kept.
func (s *Store) NewClient(
	ctx context.Context, projectID, name string, kind domain.ClientKind, events []string,
) (*Client, string, error) {
	if !clientName.MatchString(name) {
		return nil, "", fmt.Errorf("client name %q must be lowercase letters, digits and dashes, 32 at most", name)
	}
	if err := validAllowed(kind, events); err != nil {
		return nil, "", err
	}
	text, err := json.Marshal(events)
	if err != nil {
		return nil, "", fmt.Errorf("encode events: %w", err)
	}
	secret, now := newSecret("dfk_"), s.now()
	client := &Client{
		ID: projectID + clientSeparator + name, ProjectID: projectID, Name: name, Kind: kind, Events: events,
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
func (s *Store) RotateClient(ctx context.Context, projectID, id string) (string, error) {
	secret := newSecret("dfk_")
	err := affected(s.db.ExecContext(ctx,
		"UPDATE clients SET secret = ?, revoked = NULL WHERE project_id IS ? AND id IS ?", digest(secret), projectID, id))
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
func (s *Store) RevokeClient(ctx context.Context, projectID, id string) error {
	return affected(s.db.ExecContext(ctx, "UPDATE clients SET revoked = ? WHERE project_id IS ? AND id IS ?",
		s.now().Unix(), projectID, id))
}

const clientColumns = "SELECT id, project_id, name, kind, secret, events, created, revoked, used FROM clients WHERE "

func scanClient(row scanner, client *Client) error {
	var kind, events string
	var created int64
	var revoked, used sql.NullInt64
	err := row.Scan(&client.ID, &client.ProjectID, &client.Name, &kind, &client.secret, &events, &created, &revoked, &used)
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

// Clients lists a project's clients.
func (s *Store) Clients(ctx context.Context, projectID string) ([]Client, error) {
	return list(ctx, s.db, clientColumns+"project_id IS ? ORDER BY created", []any{projectID},
		func(rows *sql.Rows, each *Client) error { return scanClient(rows, each) })
}

// Client reads one client of a project.
func (s *Store) Client(ctx context.Context, projectID, id string) (*Client, error) {
	client := &Client{}
	row := s.db.QueryRowContext(ctx, clientColumns+"project_id IS ? AND id IS ?", projectID, id)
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
