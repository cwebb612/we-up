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
	database, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func pragma(t *testing.T, database *DB, name string) string {
	t.Helper()
	var value string
	if err := database.QueryRow("PRAGMA " + name).Scan(&value); err != nil {
		t.Fatalf("PRAGMA %s: %v", name, err)
	}
	return value
}

func TestOpenSetsPragmas(t *testing.T) {
	database := openTemp(t)
	want := map[string]string{
		"journal_mode": "wal",
		"synchronous":  "1",
		"foreign_keys": "1",
		"busy_timeout": "5000",
		"auto_vacuum":  "2",
	}
	for name, value := range want {
		if got := pragma(t, database, name); got != value {
			t.Errorf("PRAGMA %s = %q, want %q", name, got, value)
		}
	}
}

func TestOpenMigratesAndReopens(t *testing.T) {
	dir := t.TempDir()
	for index := range 2 {
		database, err := Open(context.Background(), dir)
		if err != nil {
			t.Fatalf("Open #%d: %v", index+1, err)
		}
		if got := pragma(t, database, "user_version"); got != "1" {
			t.Fatalf("Open #%d: user_version = %s, want 1", index+1, got)
		}
		for _, table := range []string{"user", "session", "api_key", "monitor", "heartbeat", "webhook"} {
			var count int
			database.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?", table).Scan(&count)
			if count != 1 {
				t.Errorf("table %s missing", table)
			}
		}
		if err := database.Close(); err != nil {
			t.Fatalf("Close #%d: %v", index+1, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err != nil {
		t.Fatalf("database file not in the data dir: %v", err)
	}
}

func TestOpenPathWithSpecialCharacters(t *testing.T) {
	database, err := Open(context.Background(), filepath.Join(t.TempDir(), "my data?#dir"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := database.Ping(); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaConstraints(t *testing.T) {
	database := openTemp(t)
	insert := func(monitorType string, interval, timeout int) error {
		_, err := database.Exec(`INSERT INTO monitor (name, type, target, interval_s, timeout_s, created_at, updated_at)
			VALUES ('m', ?, 'example.com', ?, ?, 0, 0)`, monitorType, interval, timeout)
		return err
	}
	if err := insert("http", 60, 10); err != nil {
		t.Fatalf("valid monitor rejected: %v", err)
	}
	for _, bad := range []struct {
		name              string
		monitorType       string
		interval, timeout int
	}{
		{"unknown type", "dns", 60, 10},
		{"interval below 10 s", "tcp", 5, 1},
		{"timeout equals interval", "tcp", 30, 30},
		{"timeout zero", "tcp", 30, 0},
	} {
		if err := insert(bad.monitorType, bad.interval, bad.timeout); err == nil {
			t.Errorf("%s: insert succeeded, want CHECK error", bad.name)
		}
	}

	if _, err := database.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (999, 0, 1)"); err == nil {
		t.Error("heartbeat for a missing monitor accepted")
	}
	database.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (1, 0, 1)")
	database.Exec("DELETE FROM monitor WHERE id = 1")
	var count int
	database.QueryRow("SELECT count(*) FROM heartbeat").Scan(&count)
	if count != 0 {
		t.Errorf("%d heartbeats left after deleting their monitor", count)
	}

	if _, err := database.Exec("INSERT INTO monitor (name, type, target, interval_s, created_at, updated_at) VALUES ('m', 'tcp', 'x:1', 'often', 0, 0)"); err == nil {
		t.Error("text interval accepted")
	}
}

func TestMigrateRejectsNewerDatabase(t *testing.T) {
	database := openTemp(t)
	database.Exec("PRAGMA user_version = 99")
	err := migrate(context.Background(), database.DB, fstest.MapFS{"0001_init.sql": {}})
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("err = %v, want 'newer' error", err)
	}
}

func TestMigrateIsAllOrNothing(t *testing.T) {
	database := openTemp(t)
	err := migrate(context.Background(), database.DB, fstest.MapFS{
		"0001_init.sql": {Data: []byte("SELECT 1;")},
		"0002_ok.sql":   {Data: []byte("CREATE TABLE extra (id INTEGER);")},
		"0003_bad.sql":  {Data: []byte("NOT SQL;")},
	})
	if err == nil || !strings.Contains(err.Error(), "0003_bad.sql") {
		t.Fatalf("err = %v, want failure naming 0003_bad.sql", err)
	}
	if got := pragma(t, database, "user_version"); got != "1" {
		t.Fatalf("user_version = %s, want 1 (nothing applied)", got)
	}
	var count int
	database.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name = 'extra'").Scan(&count)
	if count != 0 {
		t.Fatal("table from 0002 exists; want the whole run rolled back")
	}
}

func TestLoadMigrationsValidatesNames(t *testing.T) {
	for name, files := range map[string]fstest.MapFS{
		"gap":       {"0001_a.sql": {}, "0003_c.sql": {}},
		"duplicate": {"0001_a.sql": {}, "0001_b.sql": {}},
		"no 0001":   {"0002_a.sql": {}},
		"dash":      {"0001-init.sql": {}},
		"uppercase": {"0001_Init.sql": {}},
	} {
		if _, err := loadMigrations(files); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
