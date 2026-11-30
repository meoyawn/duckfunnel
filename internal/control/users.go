package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/meoyawn/duckfunnel/internal/domain"
)

const (
	sessionLife  = 60 * 24 * time.Hour
	ceremonyLife = 10 * time.Minute
	linkLife     = 7 * 24 * time.Hour
)

// User is someone who can sign in to the dashboard.
type User struct {
	ID       string
	Name     string
	Handle   []byte
	Passkeys []webauthn.Credential
}

// WebAuthnID is what an authenticator stores for the user.
func (u *User) WebAuthnID() []byte { return u.Handle }

// WebAuthnName is the name a passkey manager shows.
func (u *User) WebAuthnName() string { return u.Name }

// WebAuthnDisplayName is the name a passkey manager shows.
func (u *User) WebAuthnDisplayName() string { return u.Name }

// WebAuthnCredentials are the user's passkeys.
func (u *User) WebAuthnCredentials() []webauthn.Credential { return u.Passkeys }

// NewUser makes a user that is not saved yet.
func NewUser(name string) *User {
	return &User{ID: newID(), Name: name, Handle: []byte(newSecret(""))}
}

// User reads a user by ID.
func (s *Store) User(ctx context.Context, id string) (*User, error) {
	return s.findUser(ctx, "id IS ?", id)
}

// UserByHandle reads the user a passkey says it belongs to.
func (s *Store) UserByHandle(ctx context.Context, handle []byte) (*User, error) {
	return s.findUser(ctx, "handle IS ?", handle)
}

func (s *Store) findUser(ctx context.Context, where string, value any) (*User, error) {
	user := &User{}
	err := s.db.QueryRowContext(ctx, "SELECT id, name, handle FROM users WHERE "+where, value).
		Scan(&user.ID, &user.Name, &user.Handle)
	if err != nil {
		return nil, missing(err)
	}
	user.Passkeys, err = list(ctx, s.db, "SELECT credential FROM passkeys WHERE user_id IS ?", []any{user.ID},
		func(rows *sql.Rows, each *webauthn.Credential) error {
			var text string
			if err := rows.Scan(&text); err != nil {
				return err
			}
			return json.Unmarshal([]byte(text), each)
		})
	if err != nil {
		return nil, fmt.Errorf("passkeys of user %s: %w", user.ID, err)
	}
	return user, nil
}

// UsePasskey records a sign-in with a passkey.
func (s *Store) UsePasskey(ctx context.Context, credential *webauthn.Credential) error {
	text, err := json.Marshal(credential)
	if err != nil {
		return fmt.Errorf("encode passkey: %w", err)
	}
	return affected(s.db.ExecContext(ctx, "UPDATE passkeys SET credential = ?, used = ? WHERE id IS ?",
		string(text), s.now().Unix(), credential.ID))
}

// NewSession signs a user in and returns the session's token.
func (s *Store) NewSession(ctx context.Context, userID string) (string, time.Time, error) {
	token, now := newSecret("dfs_"), s.now()
	expires := now.Add(sessionLife)
	_, err := s.db.ExecContext(ctx, "INSERT INTO sessions VALUES (?, ?, ?, ?)",
		digest(token), userID, now.Unix(), expires.Unix())
	if err != nil {
		return "", time.Time{}, fmt.Errorf("save session: %w", err)
	}
	return token, expires, nil
}

// SessionUser is the user a session token signs in.
func (s *Store) SessionUser(ctx context.Context, token string) (*User, error) {
	var id string
	err := s.db.QueryRowContext(ctx, "SELECT user_id FROM sessions WHERE token IS ? AND expires > ?",
		digest(token), s.now().Unix()).Scan(&id)
	if err != nil {
		return nil, missing(err)
	}
	return s.User(ctx, id)
}

// EndSession signs a session out.
func (s *Store) EndSession(ctx context.Context, token string) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token IS ?", digest(token)); err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	return nil
}

// Ceremony is a passkey being made or used.
type Ceremony struct {
	Session webauthn.SessionData
	// Link is the token of the link that allows a new passkey, and its digest once saved; empty when signing in.
	Link   string
	UserID string
	Name   string
}

// NewCeremony remembers a ceremony until its second request.
func (s *Store) NewCeremony(ctx context.Context, ceremony Ceremony) (string, error) {
	session, err := json.Marshal(ceremony.Session)
	if err != nil {
		return "", fmt.Errorf("encode ceremony: %w", err)
	}
	var link any
	if ceremony.Link != "" {
		link = digest(ceremony.Link)
	}
	token := newSecret("")
	_, err = s.db.ExecContext(ctx, "INSERT INTO ceremonies VALUES (?, ?, ?, ?, ?, ?)",
		digest(token), string(session), link, ceremony.UserID, ceremony.Name, s.now().Add(ceremonyLife).Unix())
	if err != nil {
		return "", fmt.Errorf("save ceremony: %w", err)
	}
	return token, nil
}

// TakeCeremony returns a ceremony once.
func (s *Store) TakeCeremony(ctx context.Context, token string) (*Ceremony, error) {
	var session string
	var link []byte
	ceremony := &Ceremony{}
	err := s.db.QueryRowContext(ctx,
		"DELETE FROM ceremonies WHERE token IS ? AND expires > ? RETURNING session, link, user_id, name",
		digest(token), s.now().Unix()).Scan(&session, &link, &ceremony.UserID, &ceremony.Name)
	if err != nil {
		return nil, missing(err)
	}
	ceremony.Link = string(link)
	if err := json.Unmarshal([]byte(session), &ceremony.Session); err != nil {
		return nil, fmt.Errorf("decode ceremony: %w", err)
	}
	return ceremony, nil
}

// Link is a single-use link.
type Link struct {
	ID          string
	Kind        domain.LinkKind
	ProjectID   string
	ProjectName string
	Role        domain.Role
	UserID      string
	UserName    string
	Label       string
	Expires     time.Time
}

// NewInvite makes a link that lets someone join a project.
func (s *Store) NewInvite(ctx context.Context, projectID string, role domain.Role, label string) (string, error) {
	return s.newLink(ctx, domain.LinkInvite(), projectID, role.String(), nil, label)
}

// NewSignInLink makes a link that lets a user add a passkey.
func (s *Store) NewSignInLink(ctx context.Context, userID, label string) (string, error) {
	return s.newLink(ctx, domain.LinkSignIn(), nil, nil, userID, label)
}

func (s *Store) newLink(
	ctx context.Context, kind domain.LinkKind, projectID, role, userID any, label string,
) (string, error) {
	token, now := newSecret(""), s.now()
	_, err := s.db.ExecContext(ctx, "INSERT INTO links VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)",
		digest(token), newID(), kind.String(), projectID, role, userID, label, now.Unix(), now.Add(linkLife).Unix())
	if err != nil {
		return "", fmt.Errorf("save %s link: %w", kind, err)
	}
	return token, nil
}

const linkColumns = `
	SELECT l.id, l.kind, coalesce(l.project_id, ''), coalesce(p.name, ''), coalesce(l.role, ''),
	  coalesce(l.user_id, ''), coalesce(u.name, ''), l.label, l.expires
	FROM links AS l LEFT JOIN projects AS p ON p.id IS l.project_id LEFT JOIN users AS u ON u.id IS l.user_id
	WHERE l.used IS NULL AND l.expires > ? AND `

type scanner interface{ Scan(into ...any) error }

func scanLink(row scanner, link *Link) error {
	var kind, role string
	var expires int64
	err := row.Scan(&link.ID, &kind, &link.ProjectID, &link.ProjectName, &role, &link.UserID, &link.UserName,
		&link.Label, &expires)
	if err != nil {
		return err
	}
	link.Expires = time.Unix(expires, 0).UTC()
	link.Kind, err = domain.NewLinkKindFromValue(kind)
	if err != nil {
		return err
	}
	if role != "" {
		link.Role, err = domain.NewRoleFromValue(role)
	}
	return err
}

// Link reads an unused link by its token.
func (s *Store) Link(ctx context.Context, token string) (*Link, error) {
	link := &Link{}
	err := scanLink(s.db.QueryRowContext(ctx, linkColumns+"l.token IS ?", s.now().Unix(), digest(token)), link)
	if err != nil {
		return nil, missing(err)
	}
	return link, nil
}

// Invites lists a project's unused invites.
func (s *Store) Invites(ctx context.Context, projectID string) ([]Link, error) {
	return list(ctx, s.db, linkColumns+"l.project_id IS ? ORDER BY l.created DESC",
		[]any{s.now().Unix(), projectID}, func(rows *sql.Rows, each *Link) error { return scanLink(rows, each) })
}

// DeleteInvite takes an unused invite back.
func (s *Store) DeleteInvite(ctx context.Context, projectID, id string) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM links WHERE project_id IS ? AND id IS ?", projectID, id))
}

// Redeem uses a link up: it saves the passkey, for a new user when the link is an invite, and joins the project.
//
// The ceremony must have been started with the same link: a passkey is made for the user that link names.
func (s *Store) Redeem(
	ctx context.Context, token string, ceremony *Ceremony, user *User, credential *webauthn.Credential,
) error {
	if ceremony.Link != string(digest(token)) {
		return ErrNotFound
	}
	text, err := json.Marshal(credential)
	if err != nil {
		return fmt.Errorf("encode passkey: %w", err)
	}
	now := s.now().Unix()
	return s.transact(ctx, func(tx *sql.Tx) error {
		link, err := takeLink(ctx, tx, token, now)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			"INSERT INTO users VALUES (?, ?, ?, ?) ON CONFLICT (id) DO NOTHING",
			user.ID, user.Name, user.Handle, now); err != nil {
			return fmt.Errorf("save user: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO passkeys VALUES (?, ?, ?, ?, ?)",
			credential.ID, user.ID, string(text), now, now); err != nil {
			return fmt.Errorf("save passkey: %w", err)
		}
		return join(ctx, tx, link, user.ID, now)
	})
}

// Join uses an invite up for someone who is already signed in.
func (s *Store) Join(ctx context.Context, token, userID string) error {
	now := s.now().Unix()
	return s.transact(ctx, func(tx *sql.Tx) error {
		link, err := takeLink(ctx, tx, token, now)
		if err != nil {
			return err
		}
		if link.projectID == "" {
			return ErrNotFound
		}
		return join(ctx, tx, link, userID, now)
	})
}

type takenLink struct{ projectID, role string }

func takeLink(ctx context.Context, tx *sql.Tx, token string, now int64) (takenLink, error) {
	var link takenLink
	err := tx.QueryRowContext(ctx, `
		UPDATE links SET used = ? WHERE token IS ? AND used IS NULL AND expires > ?
		RETURNING coalesce(project_id, ''), coalesce(role, '')`,
		now, digest(token), now).Scan(&link.projectID, &link.role)
	return link, missing(err)
}

func join(ctx context.Context, tx *sql.Tx, link takenLink, userID string, now int64) error {
	if link.projectID == "" {
		return nil
	}
	// An invite never takes rights away from someone already in.
	_, err := tx.ExecContext(ctx, "INSERT INTO members VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
		link.projectID, userID, link.role, now)
	if err != nil {
		return fmt.Errorf("join project %s: %w", link.projectID, err)
	}
	return nil
}

// AnyOwner is the first owner of a project, for the command line; the way back in when every passkey is lost.
func (s *Store) AnyOwner(ctx context.Context, projectID string) (*User, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		"SELECT user_id FROM members WHERE project_id IS ? AND role IS ? ORDER BY created LIMIT 1",
		projectID, domain.RoleOwner().String()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("owner of project %s: %w", projectID, err)
	}
	return s.User(ctx, id)
}
