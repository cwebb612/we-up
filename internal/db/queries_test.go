package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func newMonitor(t *testing.T, d *DB, active bool) Monitor {
	t.Helper()
	m, err := d.CreateMonitor(context.Background(), Monitor{
		Name: "NAS", Type: TypeHTTP, Target: "https://nas.lan",
		Interval: time.Minute, Timeout: 10 * time.Second, Retries: 2,
		Keyword: "OK", Active: active,
	})
	if err != nil {
		t.Fatalf("CreateMonitor: %v", err)
	}
	return m
}

func beat(d *DB, t *testing.T, id int64, at time.Time, status Status) {
	t.Helper()
	if err := d.InsertHeartbeat(context.Background(), Heartbeat{MonitorID: id, Time: at, Status: status}); err != nil {
		t.Fatalf("InsertHeartbeat: %v", err)
	}
}

func TestMonitorRoundTrip(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()
	m := newMonitor(t, d, true)
	paused := newMonitor(t, d, false)

	got, err := d.GetMonitor(ctx, m.ID)
	if err != nil {
		t.Fatalf("GetMonitor: %v", err)
	}
	if got.Name != "NAS" || got.Interval != time.Minute || got.Timeout != 10*time.Second ||
		got.Retries != 2 || got.Keyword != "OK" || !got.Active || got.CertExpiresAt != nil {
		t.Fatalf("GetMonitor = %+v", got)
	}

	expires := time.Date(2027, 2, 14, 0, 0, 0, 0, time.UTC)
	if err := d.SetCertExpiry(ctx, m.ID, expires); err != nil {
		t.Fatal(err)
	}
	got, _ = d.GetMonitor(ctx, m.ID)
	if got.CertExpiresAt == nil || !got.CertExpiresAt.Equal(expires) {
		t.Fatalf("CertExpiresAt = %v, want %v", got.CertExpiresAt, expires)
	}

	active, err := d.ListActiveMonitors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || active[0].ID != m.ID {
		t.Fatalf("ListActiveMonitors = %+v, want only monitor %d (not paused %d)", active, m.ID, paused.ID)
	}

	if _, err := d.GetMonitor(ctx, 999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetMonitor(999) err = %v, want sql.ErrNoRows", err)
	}
}

func TestRecentHeartbeats(t *testing.T) {
	d, _ := openTemp(t)
	m := newMonitor(t, d, true)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	latency := int64(42)
	for i := range 5 {
		hb := Heartbeat{MonitorID: m.ID, Time: base.Add(time.Duration(i) * time.Minute), Status: StatusUp, Message: "200 OK"}
		if i == 4 {
			hb.LatencyMs = &latency
		}
		if err := d.InsertHeartbeat(context.Background(), hb); err != nil {
			t.Fatal(err)
		}
	}

	got, err := d.RecentHeartbeats(context.Background(), m.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d heartbeats, want 3", len(got))
	}
	if !got[0].Time.Equal(base.Add(2*time.Minute)) || !got[2].Time.Equal(base.Add(4*time.Minute)) {
		t.Fatalf("want the 3 newest, oldest first; got times %v, %v", got[0].Time, got[2].Time)
	}
	if got[2].LatencyMs == nil || *got[2].LatencyMs != 42 || got[0].LatencyMs != nil {
		t.Fatalf("latency not round-tripped: %v / %v", got[0].LatencyMs, got[2].LatencyMs)
	}
	if got[2].Message != "200 OK" {
		t.Fatalf("message = %q", got[2].Message)
	}
}

func TestDownSince(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }

	cases := []struct {
		name  string
		beats []Status
		want  *time.Time // nil = not down
	}{
		{"no heartbeats", nil, nil},
		{"up", []Status{StatusUp}, nil},
		{"pending", []Status{StatusUp, StatusPending}, nil},
		{"down from the start", []Status{StatusDown, StatusDown}, ptr(at(0))},
		{"down after up and pending", []Status{StatusUp, StatusPending, StatusDown, StatusDown}, ptr(at(2))},
		{"second outage", []Status{StatusDown, StatusUp, StatusPending, StatusDown}, ptr(at(3))},
		{"recovered", []Status{StatusDown, StatusUp}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, _ := openTemp(t)
			m := newMonitor(t, d, true)
			for i, st := range c.beats {
				beat(d, t, m.ID, at(i), st)
			}
			got, err := d.DownSince(context.Background(), m.ID)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case c.want == nil && got != nil:
				t.Fatalf("got %v, want nil", *got)
			case c.want != nil && (got == nil || !got.Equal(*c.want)):
				t.Fatalf("got %v, want %v", got, *c.want)
			}
		})
	}
}

func TestPruneHeartbeats(t *testing.T) {
	d, _ := openTemp(t)
	a := newMonitor(t, d, true)
	b := newMonitor(t, d, false)
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// More old rows than one batch, so the batch loop runs more than once.
	tx, _ := d.Write.Begin()
	for i := range pruneBatchSize + 10 {
		tx.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (?, ?, 1)", a.ID, cutoff.Unix()-int64(i)-1)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	beat(d, t, a.ID, cutoff, StatusUp) // exactly at the cutoff: kept
	beat(d, t, b.ID, cutoff.Add(-time.Hour), StatusUp)
	beat(d, t, b.ID, cutoff.Add(time.Hour), StatusUp)

	n, err := d.PruneHeartbeats(context.Background(), cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if n != pruneBatchSize+11 {
		t.Fatalf("deleted %d rows, want %d", n, pruneBatchSize+11)
	}
	var left int
	d.Read.QueryRow("SELECT count(*) FROM heartbeat").Scan(&left)
	if left != 2 {
		t.Fatalf("%d rows left, want 2", left)
	}
}

func ptr[T any](v T) *T { return &v }
