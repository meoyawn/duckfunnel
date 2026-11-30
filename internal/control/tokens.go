package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

const (
	accessLife  = time.Hour
	refreshLife = 60 * 24 * time.Hour
	apiLife     = 365 * 24 * time.Hour
	codeLife    = 2 * time.Minute
	hour        = time.Hour
)

// Token is an agent's way in, as the user it belongs to.
type Token struct {
	ID          string
	UserID      string
	Name        string
	OAuthClient string
	Created     time.Time
	Expires     time.Time
	Used        *time.Time
}

// NewAPIToken makes a token for a script.
func (s *Store) NewAPIToken(ctx context.Context, userID, name string) (string, error) {
	token, now := newSecret("dft_"), s.now()
	_, err := s.db.ExecContext(ctx, "INSERT INTO tokens VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL)",
		digest(token), newID(), userID, name, nil, nil, now.Unix(), now.Add(apiLife).Unix())
	if err != nil {
		return "", fmt.Errorf("save token: %w", err)
	}
	return token, nil
}

// Tokens lists a user's tokens.
func (s *Store) Tokens(ctx context.Context, userID string) ([]Token, error) {
	return list(ctx, s.db, `
		SELECT id, user_id, name, coalesce(oauth_client, ''), created, expires, used
		FROM tokens WHERE user_id IS ? ORDER BY created DESC`, []any{userID},
		func(rows *sql.Rows, each *Token) error { return scanToken(rows, each) })
}

func scanToken(row scanner, token *Token) error {
	var created, expires int64
	var used sql.NullInt64
	err := row.Scan(&token.ID, &token.UserID, &token.Name, &token.OAuthClient, &created, &expires, &used)
	if err != nil {
		return err
	}
	token.Created, token.Expires = time.Unix(created, 0).UTC(), time.Unix(expires, 0).UTC()
	if used.Valid {
		at := time.Unix(used.Int64, 0).UTC()
		token.Used = &at
	}
	return nil
}

// DeleteToken stops one of a user's tokens.
func (s *Store) DeleteToken(ctx context.Context, userID, id string) error {
	return affected(s.db.ExecContext(ctx, "DELETE FROM tokens WHERE user_id IS ? AND id IS ?", userID, id))
}

// Bearer finds the token an agent sent.
func (s *Store) Bearer(ctx context.Context, secret string) (*Token, error) {
	token, now := &Token{}, s.now()
	err := scanToken(s.db.QueryRowContext(ctx, `
		SELECT id, user_id, name, coalesce(oauth_client, ''), created, expires, used
		FROM tokens WHERE token IS ? AND expires > ?`, digest(secret), now.Unix()), token)
	if err != nil {
		return nil, missing(err)
	}
	if token.Used == nil || now.Sub(*token.Used) > hour {
		if _, err := s.db.ExecContext(ctx, "UPDATE tokens SET used = ? WHERE id IS ?", now.Unix(), token.ID); err != nil {
			return nil, fmt.Errorf("record use of token %s: %w", token.ID, err)
		}
	}
	return token, nil
}

// OAuthClient is a program that asks for access, such as claude.ai.
type OAuthClient struct {
	ID        string
	Name      string
	Redirects []string
}

// NewOAuthClient registers a program that has no metadata document of its own.
func (s *Store) NewOAuthClient(ctx context.Context, name string, redirects []string) (*OAuthClient, error) {
	text, err := json.Marshal(redirects)
	if err != nil {
		return nil, fmt.Errorf("encode redirects: %w", err)
	}
	client := &OAuthClient{ID: newSecret("dfc_"), Name: name, Redirects: redirects}
	_, err = s.db.ExecContext(ctx, "INSERT INTO oauth_clients VALUES (?, ?, ?, ?)",
		client.ID, name, string(text), s.now().Unix())
	if err != nil {
		return nil, fmt.Errorf("save OAuth client: %w", err)
	}
	return client, nil
}

// OAuthClient reads a registered program.
func (s *Store) OAuthClient(ctx context.Context, id string) (*OAuthClient, error) {
	client := &OAuthClient{}
	var redirects string
	err := s.db.QueryRowContext(ctx, "SELECT id, name, redirects FROM oauth_clients WHERE id IS ?", id).
		Scan(&client.ID, &client.Name, &redirects)
	if err != nil {
		return nil, missing(err)
	}
	if err := json.Unmarshal([]byte(redirects), &client.Redirects); err != nil {
		return nil, fmt.Errorf("redirects of OAuth client %s: %w", id, err)
	}
	return client, nil
}

// Grant is a user's yes to a program, before it is exchanged for a token.
type Grant struct {
	ClientID   string
	ClientName string
	UserID     string
	Redirect   string
	Challenge  string
}

// NewCode saves a grant and returns its single-use code.
func (s *Store) NewCode(ctx context.Context, grant Grant) (string, error) {
	code := newSecret("")
	_, err := s.db.ExecContext(ctx, "INSERT INTO oauth_codes VALUES (?, ?, ?, ?, ?, ?, ?)", digest(code),
		grant.ClientID, grant.ClientName, grant.UserID, grant.Redirect, grant.Challenge, s.now().Add(codeLife).Unix())
	if err != nil {
		return "", fmt.Errorf("save code: %w", err)
	}
	return code, nil
}

// TakeCode returns a grant once.
func (s *Store) TakeCode(ctx context.Context, code string) (*Grant, error) {
	grant := &Grant{}
	err := s.db.QueryRowContext(ctx, `
		DELETE FROM oauth_codes WHERE code IS ? AND expires > ?
		RETURNING client_id, client_name, user_id, redirect, challenge`, digest(code), s.now().Unix()).
		Scan(&grant.ClientID, &grant.ClientName, &grant.UserID, &grant.Redirect, &grant.Challenge)
	if err != nil {
		return nil, missing(err)
	}
	return grant, nil
}

// Issued is a pair of tokens for a program.
type Issued struct {
	Access  string
	Refresh string
	Life    time.Duration
}

// Issue turns a grant into tokens.
func (s *Store) Issue(ctx context.Context, grant *Grant) (*Issued, error) {
	issued, now := &Issued{newSecret("dft_"), newSecret("dfr_"), accessLife}, s.now()
	_, err := s.db.ExecContext(ctx, "INSERT INTO tokens VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL)",
		digest(issued.Access), newID(), grant.UserID, grant.ClientName, grant.ClientID, digest(issued.Refresh),
		now.Unix(), now.Add(accessLife).Unix())
	if err != nil {
		return nil, fmt.Errorf("save tokens: %w", err)
	}
	return issued, nil
}

// Refresh replaces both tokens of a program; the old pair stops working.
func (s *Store) Refresh(ctx context.Context, clientID, refresh string) (*Issued, error) {
	issued, now := &Issued{newSecret("dft_"), newSecret("dfr_"), accessLife}, s.now()
	err := affected(s.db.ExecContext(ctx, `
		UPDATE tokens SET token = ?, refresh = ?, expires = ?
		WHERE refresh IS ? AND oauth_client IS ? AND expires + ? > ?`,
		digest(issued.Access), digest(issued.Refresh), now.Add(accessLife).Unix(),
		digest(refresh), clientID, int64(refreshLife.Seconds()), now.Unix()))
	if err != nil {
		return nil, err
	}
	return issued, nil
}

// RevokeOAuth stops the pair that either of its tokens names.
func (s *Store) RevokeOAuth(ctx context.Context, secret string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM tokens WHERE oauth_client IS NOT NULL AND (token IS ? OR refresh IS ?)",
		digest(secret), digest(secret))
	if err != nil {
		return fmt.Errorf("revoke token: %w", err)
	}
	return nil
}
