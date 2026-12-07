// Package db opens the We Up SQLite database and applies migrations.
//
// The database uses two pools on the same file:
//   - Write: exactly one connection. Every INSERT/UPDATE/DELETE goes here,
//     so writers never fight for the lock (no SQLITE_BUSY between our own writes).
//   - Read: up to four read-only connections. WAL mode lets them run while
//     the writer commits.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// FileName is the database file inside the data directory.
const FileName = "we-up.db"

const readPoolSize = 4

// DB holds the write and read pools.
type DB struct {
	Write *sql.DB
	Read  *sql.DB
}

// Open creates dataDir if needed, opens (or creates) the database in it,
// and applies all pending migrations.
func Open(ctx context.Context, dataDir string) (*DB, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(dataDir, FileName))
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	return OpenFile(ctx, path)
}

// OpenFile opens the database at path. See Open.
func OpenFile(ctx context.Context, path string) (*DB, error) {
	// auto_vacuum must be first: it only takes effect on a database that has
	// no tables yet. On an existing database it is a no-op.
	write, err := openPool(path, 1, true,
		"auto_vacuum(INCREMENTAL)",
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"foreign_keys(1)",
		"busy_timeout(5000)",
	)
	if err != nil {
		return nil, err
	}
	// Connect now so the file exists and WAL mode is set before readers open.
	if err := write.PingContext(ctx); err != nil {
		write.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	if err := migrate(ctx, write, migrationFiles); err != nil {
		write.Close()
		return nil, err
	}

	read, err := openPool(path, readPoolSize, false,
		"foreign_keys(1)",
		"busy_timeout(5000)",
		"query_only(1)",
	)
	if err != nil {
		write.Close()
		return nil, err
	}
	if err := read.PingContext(ctx); err != nil {
		write.Close()
		read.Close()
		return nil, fmt.Errorf("open read pool: %w", err)
	}

	return &DB{Write: write, Read: read}, nil
}

// openPool opens a pool with the given PRAGMAs applied to every new connection.
//
// For the write pool, immediate=true makes BEGIN take the write lock at once
// instead of at the first write. That avoids SQLITE_BUSY on a lock upgrade in
// the middle of a transaction. Read pools must not use it, because it would
// make every read transaction compete with the writer.
func openPool(path string, size int, immediate bool, pragmas ...string) (*sql.DB, error) {
	q := url.Values{}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	if immediate {
		q.Set("_txlock", "immediate")
	}
	dsn := (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String()

	pool, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	pool.SetMaxOpenConns(size)
	pool.SetMaxIdleConns(size)
	pool.SetConnMaxLifetime(0)
	pool.SetConnMaxIdleTime(0)
	return pool, nil
}

// Ping checks that both pools can reach the database.
func (d *DB) Ping(ctx context.Context) error {
	return errors.Join(d.Write.PingContext(ctx), d.Read.PingContext(ctx))
}

// Close runs PRAGMA optimize (keeps query plans good over time) and closes
// both pools.
func (d *DB) Close() error {
	_, optErr := d.Write.Exec("PRAGMA optimize")
	return errors.Join(optErr, d.Read.Close(), d.Write.Close())
}
