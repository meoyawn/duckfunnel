// Package warehouse keeps one project's events in one DuckDB file.
package warehouse

import (
	"context"
	"database/sql"
	"database/sql/driver"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/duckdb/duckdb-go/v2"
)

const (
	ownerOnly     = 0o700
	maxReaders    = 4
	memoryLimit   = "384MB"
	threads       = "2"
	maxSpill      = "2GB"
	databaseFile  = "events.duckdb"
	snapshotFile  = "snapshot.duckdb"
	openTimeout   = 30 * time.Second
	snapshotsPath = "snapshots"
	backupsPath   = "backups"
	// inUTC has DuckDB read a TIMESTAMP, which every time here is, as UTC when it meets a time with a time zone, such
	// as now() or a parameter whose type it can't tell. Left alone, it takes the machine's time zone.
	inUTC = "SET GLOBAL TimeZone = 'UTC'"
)

//go:embed schema.sql
var schema string

// Warehouse is one project's events.
type Warehouse struct {
	directory string
	db        *sql.DB
	writer    *sql.Conn
	queue     chan *write
	stopped   chan struct{}
	stop      context.CancelFunc
	// writes counts committed batches, so a snapshot knows when it is stale.
	writes    atomic.Int64
	snapshots snapshots
}

// Open opens the project's DuckDB file in a directory, creating both when absent.
func Open(directory string) (*Warehouse, error) {
	for _, name := range []string{"", snapshotsPath, backupsPath} {
		path := filepath.Join(directory, name)
		if err := os.MkdirAll(path, ownerOnly); err != nil {
			return nil, fmt.Errorf("make warehouse directory %q: %w", path, err)
		}
	}
	connector, err := duckdb.NewConnector(filepath.Join(directory, databaseFile), nil)
	if err != nil {
		return nil, fmt.Errorf("open warehouse %q: %w", directory, err)
	}
	db := sql.OpenDB(connector)
	// One connection writes; the rest read.
	db.SetMaxOpenConns(maxReaders + 1)

	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	writer, err := prepare(ctx, db, directory)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("prepare warehouse %q: %w", directory, err)
	}
	running, stop := context.WithCancel(context.Background())
	w := &Warehouse{
		directory: directory, db: db, writer: writer, stop: stop,
		queue: make(chan *write, queueLength), stopped: make(chan struct{}),
	}
	go w.run(running)
	return w, nil
}

func prepare(ctx context.Context, db *sql.DB, directory string) (*sql.Conn, error) {
	writer, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	settings := []string{
		inUTC,
		"SET memory_limit = '" + memoryLimit + "'",
		"SET threads = " + threads,
		"SET preserve_insertion_order = false",
		"SET temp_directory = " + quote(filepath.Join(directory, "spill")),
		"SET max_temp_directory_size = '" + maxSpill + "'",
		// Snapshots and backups are the only other files this database may touch.
		"SET allowed_directories = [" + quote(filepath.Join(directory, snapshotsPath)) + ", " +
			quote(filepath.Join(directory, backupsPath)) + "]",
		"SET enable_external_access = false",
		"SET lock_configuration = true",
	}
	for _, setting := range settings {
		if _, err := writer.ExecContext(ctx, setting); err != nil {
			return nil, fmt.Errorf("%s: %w", setting, err)
		}
	}
	if _, err := writer.ExecContext(ctx, schema); err != nil {
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return writer, nil
}

// Close commits what is queued and closes the file.
func (w *Warehouse) Close() error {
	w.stop()
	<-w.stopped
	if err := w.writer.Close(); err != nil {
		return fmt.Errorf("close writer: %w", err)
	}
	if err := w.db.Close(); err != nil {
		return fmt.Errorf("close warehouse %q: %w", w.directory, err)
	}
	return nil
}

// transact runs a change on the writer's connection, all or nothing.
func (w *Warehouse) transact(ctx context.Context, change func(tx *sql.Tx) error) error {
	tx, err := w.writer.BeginTx(ctx, nil)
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
	w.writes.Add(1)
	return nil
}

// marks is the placeholders of one row, "(?, ?)", repeated.
func marks(rows, columns int) string {
	row := "(" + strings.TrimSuffix(strings.Repeat("?, ", columns), ", ") + ")"
	return strings.TrimSuffix(strings.Repeat(row+", ", rows), ", ")
}

func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", "''") + "'" }

// null stores an empty string as NULL.
func null(text string) driver.Value {
	if text == "" {
		return nil
	}
	return text
}

func nullTime(at time.Time) driver.Value {
	if at.IsZero() {
		return nil
	}
	return at.UTC()
}
