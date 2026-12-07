// Package db opens the We Up SQLite database and holds every query.
//
// All times are stored as unix seconds (UTC). See migrations/ for the schema.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// FileName is the database file inside the data directory.
const FileName = "we-up.db"

// DB is the We Up database. It embeds *sql.DB, so callers use the normal
// database/sql methods.
type DB struct {
	*sql.DB
}

// pragmas run on every new connection. auto_vacuum is first because it only
// takes effect before the first table exists.
var pragmas = []string{
	"auto_vacuum(INCREMENTAL)",
	"journal_mode(WAL)", // readers do not block the writer
	"synchronous(NORMAL)",
	"foreign_keys(1)",
	"busy_timeout(5000)", // wait up to 5 s for another writer instead of failing
}

// Open creates dataDir if needed, opens (or creates) the database in it,
// and applies pending migrations.
func Open(ctx context.Context, dataDir string) (*DB, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(dataDir, FileName))
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	q := url.Values{}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	// BEGIN takes the write lock at once, so a transaction never fails
	// half-way when it tries to upgrade a read lock to a write lock.
	q.Set("_txlock", "immediate")
	dsn := (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String()

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	// A few connections are plenty for a home lab. WAL lets reads run while
	// one connection writes; busy_timeout queues the rare second writer.
	sqlDB.SetMaxOpenConns(4)

	migrations, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		sqlDB.Close()
		return nil, err
	}
	if err := migrate(ctx, sqlDB, migrations); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}
	return &DB{sqlDB}, nil
}

// Close runs PRAGMA optimize (keeps query plans good over time) and closes
// the database.
func (d *DB) Close() error {
	_, _ = d.Exec("PRAGMA optimize")
	return d.DB.Close()
}
