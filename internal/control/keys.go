package control

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/meoyawn/duckfunnel/internal/domain"
)

// NewOwnerKey gives a project's owner a key to sign in with, and makes the owner the first time.
//
// A key is replaced when it may have leaked, so whatever it could have opened or made goes with it: the owner's
// sessions, passkeys and tokens, and the project's unused invites.
func (s *Store) NewOwnerKey(ctx context.Context, projectID, name string) (string, error) {
	key, now := newSecret("dfk_"), s.now().Unix()
	err := s.transact(ctx, func(tx *sql.Tx) error {
		var id string
		err := tx.QueryRowContext(ctx, `
			SELECT u.id FROM keys AS k JOIN users AS u ON u.id IS k.user_id JOIN members AS m ON m.user_id IS u.id
			WHERE m.project_id IS ? AND m.role IS ? AND u.name IS ?`,
			projectID, domain.RoleOwner().String(), name).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			id, err = newOwner(ctx, tx, projectID, name, now)
		}
		if err != nil {
			return err
		}
		for _, query := range []string{
			"DELETE FROM sessions WHERE user_id IS ?", "DELETE FROM passkeys WHERE user_id IS ?",
			"DELETE FROM ceremonies WHERE user_id IS ?", "DELETE FROM links WHERE user_id IS ?",
			"DELETE FROM tokens WHERE user_id IS ?", "DELETE FROM oauth_codes WHERE user_id IS ?",
		} {
			if _, err := tx.ExecContext(ctx, query, id); err != nil {
				return fmt.Errorf("sign owner out: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM links WHERE project_id IS ? AND used IS NULL", projectID); err != nil {
			return fmt.Errorf("take invites back: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO keys VALUES (?, ?, ?)
			ON CONFLICT (user_id) DO UPDATE SET key = excluded.key, created = excluded.created`,
			id, digest(key), now); err != nil {
			return fmt.Errorf("save key: %w", err)
		}
		return nil
	})
	return key, err
}

func newOwner(ctx context.Context, tx *sql.Tx, projectID, name string, now int64) (string, error) {
	user := NewUser(name)
	if _, err := tx.ExecContext(ctx, "INSERT INTO users VALUES (?, ?, ?, ?)",
		user.ID, user.Name, user.Handle, now); err != nil {
		return "", fmt.Errorf("save owner: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO members VALUES (?, ?, ?, ?)",
		projectID, user.ID, domain.RoleOwner().String(), now); err != nil {
		return "", fmt.Errorf("join project %s: %w", projectID, err)
	}
	return user.ID, nil
}

// KeyUser is the ID of the user a name and a key sign in.
func (s *Store) KeyUser(ctx context.Context, name, key string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id FROM keys AS k JOIN users AS u ON u.id IS k.user_id
		WHERE k.key IS ? AND u.name IS ? COLLATE NOCASE`, digest(key), name).Scan(&id)
	return id, missing(err)
}

// HasPasskeys says whether anyone signs in with a passkey.
func (s *Store) HasPasskeys(ctx context.Context) (bool, error) {
	var has bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM passkeys)").Scan(&has); err != nil {
		return false, fmt.Errorf("look for passkeys: %w", err)
	}
	return has, nil
}
