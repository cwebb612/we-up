package db

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func openTemp(t *testing.T) *DB {
	t.Helper()
	d, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func pragma(t *testing.T, d *DB, name string) string {
	t.Helper()
	var v string
	if err := d.QueryRow("PRAGMA " + name).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", name, err)
	}
	return v
}

func TestOpenSetsPragmas(t *testing.T) {
	d := openTemp(t)
	want := map[string]string{
		"journal_mode": "wal",
		"synchronous":  "1", // NORMAL
		"foreign_keys": "1",
		"busy_timeout": "5000",
		"auto_vacuum":  "2", // INCREMENTAL
	}
	for name, v := range want {
		if got := pragma(t, d, name); got != v {
			t.Errorf("PRAGMA %s = %q, want %q", name, got, v)
		}
	}
}

func TestOpenMigratesAndReopens(t *testing.T) {
	dir := t.TempDir()
	for i := range 2 { // the second Open finds nothing to migrate
		d, err := Open(context.Background(), dir)
		if err != nil {
			t.Fatalf("Open #%d: %v", i+1, err)
		}
		if got := pragma(t, d, "user_version"); got != "1" {
			t.Fatalf("Open #%d: user_version = %s, want 1", i+1, got)
		}
		for _, table := range []string{"user", "session", "api_key", "monitor", "heartbeat", "webhook"} {
			var n int
			d.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?", table).Scan(&n)
			if n != 1 {
				t.Errorf("table %s missing", table)
			}
		}
		if err := d.Close(); err != nil {
			t.Fatalf("Close #%d: %v", i+1, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err != nil {
		t.Fatalf("database file not in the data dir: %v", err)
	}
}

func TestOpenPathWithSpecialCharacters(t *testing.T) {
	d, err := Open(context.Background(), filepath.Join(t.TempDir(), "my data?#dir"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if err := d.Ping(); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaConstraints(t *testing.T) {
	d := openTemp(t)
	insert := func(typ string, interval, timeout int) error {
		_, err := d.Exec(`INSERT INTO monitor (name, type, target, interval_s, timeout_s, created_at, updated_at)
			VALUES ('m', ?, 'example.com', ?, ?, 0, 0)`, typ, interval, timeout)
		return err
	}
	if err := insert("http", 60, 10); err != nil {
		t.Fatalf("valid monitor rejected: %v", err)
	}
	for _, bad := range []struct {
		name              string
		typ               string
		interval, timeout int
	}{
		{"unknown type", "dns", 60, 10},
		{"interval below 10 s", "tcp", 5, 1},
		{"timeout equals interval", "tcp", 30, 30},
		{"timeout zero", "tcp", 30, 0},
	} {
		if err := insert(bad.typ, bad.interval, bad.timeout); err == nil {
			t.Errorf("%s: insert succeeded, want CHECK error", bad.name)
		}
	}

	// Foreign keys: a heartbeat needs a monitor, and deleting the monitor
	// deletes its heartbeats.
	if _, err := d.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (999, 0, 1)"); err == nil {
		t.Error("heartbeat for a missing monitor accepted")
	}
	d.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (1, 0, 1)")
	d.Exec("DELETE FROM monitor WHERE id = 1")
	var n int
	d.QueryRow("SELECT count(*) FROM heartbeat").Scan(&n)
	if n != 0 {
		t.Errorf("%d heartbeats left after deleting their monitor", n)
	}

	// STRICT tables reject wrong types instead of storing them.
	if _, err := d.Exec("INSERT INTO monitor (name, type, target, interval_s, created_at, updated_at) VALUES ('m', 'tcp', 'x:1', 'often', 0, 0)"); err == nil {
		t.Error("text interval accepted")
	}
}

func TestMigrateRejectsNewerDatabase(t *testing.T) {
	d := openTemp(t)
	d.Exec("PRAGMA user_version = 99")
	err := migrate(context.Background(), d.DB, fstest.MapFS{"0001_init.sql": {}})
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("err = %v, want 'newer' error", err)
	}
}

func TestMigrateIsAllOrNothing(t *testing.T) {
	d := openTemp(t) // at version 1
	err := migrate(context.Background(), d.DB, fstest.MapFS{
		"0001_init.sql": {Data: []byte("SELECT 1;")},
		"0002_ok.sql":   {Data: []byte("CREATE TABLE extra (id INTEGER);")},
		"0003_bad.sql":  {Data: []byte("NOT SQL;")},
	})
	if err == nil || !strings.Contains(err.Error(), "0003_bad.sql") {
		t.Fatalf("err = %v, want failure naming 0003_bad.sql", err)
	}
	if got := pragma(t, d, "user_version"); got != "1" {
		t.Fatalf("user_version = %s, want 1 (nothing applied)", got)
	}
	var n int
	d.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name = 'extra'").Scan(&n)
	if n != 0 {
		t.Fatal("table from 0002 exists; want the whole run rolled back")
	}
}

func TestLoadMigrationsValidatesNames(t *testing.T) {
	for name, fsys := range map[string]fstest.MapFS{
		"gap":       {"0001_a.sql": {}, "0003_c.sql": {}},
		"duplicate": {"0001_a.sql": {}, "0001_b.sql": {}},
		"no 0001":   {"0002_a.sql": {}},
		"dash":      {"0001-init.sql": {}},
		"uppercase": {"0001_Init.sql": {}},
	} {
		if _, err := loadMigrations(fsys); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
