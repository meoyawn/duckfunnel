package warehouse

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const snapshotAge = time.Minute

// snapshots guards the copy that agents' SQL runs on.
type snapshots struct {
	mu     sync.Mutex
	path   string
	made   time.Time
	writes int64
}

func (s *snapshots) drop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("drop snapshot: %w", err)
	}
	s.path = ""
	return nil
}

// snapshotTables is what agents may see: no accounts, emails, installs or visitors.
func snapshotTables() []string {
	return []string{
		`CREATE TABLE snap.events AS
		 SELECT id, "time", received, source, "name", person, path, channel, referrer, utm_source, utm_medium,
		   utm_campaign, utm_term, utm_content, country, os, os_version, browser, device, app_version, amount,
		   currency, properties::JSON AS properties
		 FROM activity ORDER BY "time"`,
		`CREATE TABLE snap.people AS
		 SELECT p.id AS person, p.account IS NOT NULL AS has_account, p.first_seen, max(a."time") AS last_seen,
		   p.touched AS first_touch, p.channel, p.referrer, p.utm_source, p.utm_medium, p.utm_campaign,
		   p.utm_term, p.utm_content, p.landing, p.country
		 FROM origins AS p JOIN activity AS a ON a.person = p.id
		 GROUP BY ALL`,
	}
}

// Snapshot returns the path of a recent copy of the project's events, made for agents' SQL.
func (w *Warehouse) Snapshot(ctx context.Context) (string, time.Time, error) {
	w.snapshots.mu.Lock()
	defer w.snapshots.mu.Unlock()
	writes := w.writes.Load()
	fresh := writes == w.snapshots.writes || time.Since(w.snapshots.made) < snapshotAge
	if w.snapshots.path != "" && fresh {
		return w.snapshots.path, w.snapshots.made, nil
	}
	directory := filepath.Join(w.directory, snapshotsPath)
	made := time.Now().UTC()
	building := filepath.Join(directory, strconv.FormatInt(made.UnixNano(), 10)+".building")
	if err := w.copyTo(ctx, building, snapshotTables()); err != nil {
		return "", time.Time{}, err
	}
	// Readers of the old copy keep it open; the new one takes its name.
	path := filepath.Join(directory, snapshotFile)
	if err := os.Rename(building, path); err != nil {
		return "", time.Time{}, fmt.Errorf("name snapshot: %w", err)
	}
	w.snapshots.path, w.snapshots.made, w.snapshots.writes = path, made, writes
	return path, made, nil
}

// Backup writes a full copy of the project's file.
func (w *Warehouse) Backup(ctx context.Context) (string, error) {
	directory := filepath.Join(w.directory, backupsPath)
	building := filepath.Join(directory, "events.building")
	if err := os.Remove(building); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("remove unfinished backup: %w", err)
	}
	if err := w.copyTo(ctx, building, []string{"COPY FROM DATABASE events TO snap"}); err != nil {
		return "", err
	}
	path := filepath.Join(directory, databaseFile)
	if err := os.Rename(building, path); err != nil {
		return "", fmt.Errorf("name backup: %w", err)
	}
	return path, nil
}

// copyTo fills a new DuckDB file from this one, in one read transaction.
func (w *Warehouse) copyTo(ctx context.Context, path string, statements []string) (err error) {
	conn, err := w.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "ATTACH "+quote(path)+" AS snap"); err != nil {
		return fmt.Errorf("attach copy: %w", err)
	}
	defer func() {
		// A cancelled request must still let go of the file.
		_, detachErr := conn.ExecContext(context.WithoutCancel(ctx), "DETACH snap")
		err = errors.Join(err, detachErr)
		if err != nil {
			_ = os.Remove(path)
		}
	}()
	for _, statement := range statements {
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("copy: %w", err)
		}
	}
	return nil
}
