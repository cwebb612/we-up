package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func openTemp(t *testing.T) (*DB, string) {
	t.Helper()
	dir := t.TempDir()
	d, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d, dir
}

func pragma(t *testing.T, db *sql.DB, name string) string {
	t.Helper()
	var v string
	if err := db.QueryRow("PRAGMA " + name).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", name, err)
	}
	return v
}

func TestOpenSetsPragmas(t *testing.T) {
	d, _ := openTemp(t)

	checks := []struct {
		db   *sql.DB
		name string
		want string
	}{
		{d.Write, "journal_mode", "wal"},
		{d.Write, "synchronous", "1"}, // NORMAL
		{d.Write, "foreign_keys", "1"},
		{d.Write, "busy_timeout", "5000"},
		{d.Write, "auto_vacuum", "2"}, // INCREMENTAL
		{d.Read, "journal_mode", "wal"},
		{d.Read, "foreign_keys", "1"},
		{d.Read, "query_only", "1"},
	}
	for _, c := range checks {
		if got := pragma(t, c.db, c.name); got != c.want {
			t.Errorf("PRAGMA %s = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestOpenMigratesToLatest(t *testing.T) {
	d, _ := openTemp(t)
	if got, want := pragma(t, d.Write, "user_version"), "1"; got != want {
		t.Fatalf("user_version = %s, want %s", got, want)
	}
	if SchemaVersion() != 1 {
		t.Fatalf("SchemaVersion() = %d, want 1", SchemaVersion())
	}
	for _, table := range []string{"user", "session", "api_key", "monitor", "heartbeat", "webhook"} {
		var n int
		err := d.Read.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?", table).Scan(&n)
		if err != nil || n != 1 {
			t.Errorf("table %s missing (n=%d, err=%v)", table, n, err)
		}
	}
}

func TestReopenIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		d, err := Open(ctx, dir)
		if err != nil {
			t.Fatalf("Open #%d: %v", i+1, err)
		}
		if got := pragma(t, d.Write, "user_version"); got != "1" {
			t.Fatalf("Open #%d: user_version = %s", i+1, got)
		}
		if got := pragma(t, d.Write, "auto_vacuum"); got != "2" {
			t.Fatalf("Open #%d: auto_vacuum = %s", i+1, got)
		}
		if err := d.Close(); err != nil {
			t.Fatalf("Close #%d: %v", i+1, err)
		}
	}
}

func TestReadPoolRejectsWrites(t *testing.T) {
	d, _ := openTemp(t)
	_, err := d.Read.Exec("INSERT INTO webhook (name, url, created_at) VALUES ('x', 'http://x', 0)")
	if err == nil {
		t.Fatal("write through read pool succeeded; want query_only error")
	}
}

func TestSchemaConstraints(t *testing.T) {
	d, _ := openTemp(t)
	insert := func(typ string, interval, timeout int) error {
		_, err := d.Write.Exec(`INSERT INTO monitor (name, type, target, interval_s, timeout_s, created_at, updated_at)
			VALUES ('m', ?, 'example.com', ?, ?, 0, 0)`, typ, interval, timeout)
		return err
	}
	if err := insert("http", 60, 10); err != nil {
		t.Fatalf("valid monitor rejected: %v", err)
	}
	bad := []struct {
		name              string
		typ               string
		interval, timeout int
	}{
		{"unknown type", "dns", 60, 10},
		{"interval below 10 s", "tcp", 5, 1},
		{"timeout equals interval", "tcp", 30, 30},
		{"timeout zero", "tcp", 30, 0},
	}
	for _, b := range bad {
		if err := insert(b.typ, b.interval, b.timeout); err == nil {
			t.Errorf("%s: insert succeeded, want CHECK error", b.name)
		}
	}

	// Foreign keys are on: a heartbeat needs an existing monitor,
	// and deleting a monitor deletes its heartbeats.
	if _, err := d.Write.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (999, 0, 1)"); err == nil {
		t.Error("heartbeat for missing monitor accepted; want FOREIGN KEY error")
	}
	if _, err := d.Write.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (1, 0, 1)"); err != nil {
		t.Fatalf("insert heartbeat: %v", err)
	}
	if _, err := d.Write.Exec("DELETE FROM monitor WHERE id = 1"); err != nil {
		t.Fatalf("delete monitor: %v", err)
	}
	var n int
	if err := d.Read.QueryRow("SELECT count(*) FROM heartbeat").Scan(&n); err != nil || n != 0 {
		t.Fatalf("heartbeats after monitor delete = %d (err=%v), want 0", n, err)
	}

	// STRICT tables reject wrong types instead of storing them.
	if _, err := d.Write.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (1, 'yesterday', 1)"); err == nil {
		t.Error("text time accepted; want STRICT type error")
	}
}

func TestMigrateRejectsNewerDatabase(t *testing.T) {
	d, _ := openTemp(t)
	if _, err := d.Write.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	err := migrate(context.Background(), d.Write, migrationFiles)
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("err = %v, want 'newer' error", err)
	}
}

func TestMigrateRollsBackFailedMigration(t *testing.T) {
	d, _ := openTemp(t)
	fsys := fstest.MapFS{
		"0001_init.sql": {Data: []byte("SELECT 1;")},
		"0002_ok.sql":   {Data: []byte("CREATE TABLE extra (id INTEGER PRIMARY KEY);")},
		"0003_bad.sql":  {Data: []byte("CREATE TABLE half (id INTEGER); THIS IS NOT SQL;")},
	}
	err := migrate(context.Background(), d.Write, fsys)
	if err == nil || !strings.Contains(err.Error(), "0003_bad.sql") {
		t.Fatalf("err = %v, want failure naming 0003_bad.sql", err)
	}
	if got := pragma(t, d.Write, "user_version"); got != "2" {
		t.Fatalf("user_version = %s, want 2 (0002 applied, 0003 rolled back)", got)
	}
	var n int
	d.Write.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name = 'half'").Scan(&n)
	if n != 0 {
		t.Fatal("table from failed migration exists; want rollback")
	}
}

func TestLoadMigrationsValidatesNames(t *testing.T) {
	cases := map[string]fstest.MapFS{
		"gap":       {"0001_a.sql": {}, "0003_c.sql": {}},
		"duplicate": {"0001_a.sql": {}, "0001_b.sql": {}},
		"no zero":   {"0002_a.sql": {}},
		"bad name":  {"0001-init.sql": {}},
		"uppercase": {"0001_Init.sql": {}},
	}
	for name, fsys := range cases {
		if _, err := loadMigrations(fsys); err == nil {
			t.Errorf("%s: loadMigrations succeeded, want error", name)
		}
	}
	if _, err := loadMigrations(migrationFiles); err != nil {
		t.Fatalf("embedded migrations invalid: %v", err)
	}
}

func TestOpenPathWithSpaces(t *testing.T) {
	dir := t.TempDir() + "/my data?#dir"
	d, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if err := d.Ping(context.Background()); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err != nil {
		t.Fatalf("database file not at expected path: %v", err)
	}
}
