// Package control keeps users, the project, clients and tokens in one SQLite file.
package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite" // The driver.
)

const (
	ownerOnly   = 0o700
	secretBytes = 32
	fileName    = "control.sqlite"
)

//go:embed schema.sql
var schema string

// ErrNotFound means there is no such row, or it has expired.
var ErrNotFound = errors.New("not found")

// Store is the control database.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open opens the control database in a directory, creating both when absent.
func Open(ctx context.Context, directory string) (*Store, error) {
	if err := os.MkdirAll(directory, ownerOnly); err != nil {
		return nil, fmt.Errorf("make data directory %q: %w", directory, err)
	}
	pragmas := url.Values{"_pragma": {
		"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(ON)",
	}, "_txlock": {"immediate"}}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(directory, fileName)+"?"+pragmas.Encode())
	if err != nil {
		return nil, fmt.Errorf("open control database %q: %w", directory, err)
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("create control schema: %w", err)
	}
	store := &Store{db: db, now: time.Now}
	if err := store.ensureProject(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Backup writes a copy of the database, replacing the last one.
func (s *Store) Backup(ctx context.Context, path string) error {
	building := path + ".building"
	if err := os.RemoveAll(building); err != nil {
		return fmt.Errorf("remove unfinished backup %q: %w", building, err)
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", building); err != nil {
		return fmt.Errorf("copy control database: %w", err)
	}
	if err := os.Rename(building, path); err != nil {
		return fmt.Errorf("name backup %q: %w", path, err)
	}
	return nil
}

// Sweep deletes what has expired.
func (s *Store) Sweep(ctx context.Context) error {
	now := s.now().Unix()
	for _, query := range []string{
		"DELETE FROM sessions WHERE expires < ?",
		"DELETE FROM ceremonies WHERE expires < ?",
		"DELETE FROM oauth_codes WHERE expires < ?",
		"DELETE FROM links WHERE expires < ?",
	} {
		if _, err := s.db.ExecContext(ctx, query, now); err != nil {
			return fmt.Errorf("sweep: %w", err)
		}
	}
	// A token stays refreshable for a while after it expires.
	if _, err := s.db.ExecContext(ctx, "DELETE FROM tokens WHERE expires + ? < ?",
		int64(refreshLife.Seconds()), now); err != nil {
		return fmt.Errorf("sweep tokens: %w", err)
	}
	return nil
}

func (s *Store) transact(ctx context.Context, change func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := change(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// newSecret makes an unguessable token with a prefix that says what it is.
func newSecret(prefix string) string {
	bytes := make([]byte, secretBytes)
	// crypto/rand never returns an error.
	_, _ = rand.Read(bytes)
	return prefix + base64.RawURLEncoding.EncodeToString(bytes)
}

// digest is how a token is stored: the tokens are random, so a plain hash is enough.
func digest(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func newID() string { return uuid.NewString() }

func affected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func list[T any](
	ctx context.Context, db *sql.DB, query string, args []any, scan func(rows *sql.Rows, each *T) error,
) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := []T{}
	for rows.Next() {
		var each T
		if err := scan(rows, &each); err != nil {
			return nil, err
		}
		found = append(found, each)
	}
	return found, rows.Err()
}
