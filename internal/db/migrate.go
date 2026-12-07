package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
)

// Migrations are numbered SQL files: 0001_init.sql, 0002_add_x.sql, ...
// Never edit a migration that has shipped; add a new one.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

var migrationName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.sql$`)

type migration struct {
	name string
	sql  string
}

// loadMigrations reads the migrations in fsys in version order. Versions
// must start at 0001 with no gaps, so a typo in a file name fails the tests
// instead of silently skipping a migration.
func loadMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, ".") // sorted by name
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	var out []migration
	for _, e := range entries {
		m := migrationName.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration %q: name must look like 0001_some_name.sql", e.Name())
		}
		if version, _ := strconv.Atoi(m[1]); version != len(out)+1 {
			return nil, fmt.Errorf("migration %s: expected version %04d (no gaps or duplicates)", e.Name(), len(out)+1)
		}
		body, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", e.Name(), err)
		}
		out = append(out, migration{name: e.Name(), sql: string(body)})
	}
	return out, nil
}

// migrate applies the migrations newer than PRAGMA user_version.
//
// Everything runs in one transaction. BEGIN takes the write lock first
// (_txlock=immediate), so if two processes start at once, the second one
// waits and then sees the new version. A failed migration changes nothing.
func migrate(ctx context.Context, db *sql.DB, fsys fs.FS) error {
	migrations, err := loadMigrations(fsys)
	if err != nil {
		return err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	switch {
	case version == len(migrations):
		return nil
	case version > len(migrations):
		return fmt.Errorf("database schema version %d is newer than this binary supports (%d): use a newer we-up or restore a backup",
			version, len(migrations))
	}

	for _, m := range migrations[version:] {
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
	}
	// PRAGMA does not accept bound parameters; the number comes from us.
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = "+strconv.Itoa(len(migrations))); err != nil {
		return fmt.Errorf("set schema version: %w", err)
	}
	return tx.Commit()
}
