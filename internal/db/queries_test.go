package db

import (
	"context"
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
	d := openTemp(t)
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
	if err := d.SetCert(ctx, m.ID, expires, 7); err != nil {
		t.Fatal(err)
	}
	got, _ = d.GetMonitor(ctx, m.ID)
	if got.CertExpiresAt == nil || !got.CertExpiresAt.Equal(expires) || got.CertAlertDays != 7 {
		t.Fatalf("certificate = %v, %d days; want %v, 7 days", got.CertExpiresAt, got.CertAlertDays, expires)
	}

	// Only SetCert writes the certificate fields. UpdateMonitor keeps them,
	// unless the target changes.
	edit := got
	edit.Name, edit.CertExpiresAt, edit.CertAlertDays = "NAS 2", nil, 0
	if got, err = d.UpdateMonitor(ctx, edit); err != nil || got.CertExpiresAt == nil || got.CertAlertDays != 7 {
		t.Fatalf("rename: %v, certificate = %v, %d days; want kept", err, got.CertExpiresAt, got.CertAlertDays)
	}
	edit.Target = "https://other.lan"
	if got, err = d.UpdateMonitor(ctx, edit); err != nil || got.CertExpiresAt != nil || got.CertAlertDays != 0 {
		t.Fatalf("new target: %v, certificate = %v, %d days; want cleared", err, got.CertExpiresAt, got.CertAlertDays)
	}
	if err := d.SetCert(ctx, 999, expires, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetCert(999) err = %v, want ErrNotFound", err)
	}

	active, err := d.ListActiveMonitors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || active[0].ID != m.ID {
		t.Fatalf("ListActiveMonitors = %+v, want only monitor %d (not paused %d)", active, m.ID, paused.ID)
	}

	if _, err := d.GetMonitor(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetMonitor(999) err = %v, want ErrNotFound", err)
	}
}

func TestRecentHeartbeats(t *testing.T) {
	d := openTemp(t)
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
		want  time.Time // zero = not down
	}{
		{"no heartbeats", nil, time.Time{}},
		{"down from the start", []Status{StatusDown, StatusDown}, at(0)},
		{"down after up and pending", []Status{StatusUp, StatusPending, StatusDown, StatusDown}, at(2)},
		{"second outage", []Status{StatusDown, StatusUp, StatusPending, StatusDown}, at(3)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := openTemp(t)
			m := newMonitor(t, d, true)
			for i, st := range c.beats {
				beat(d, t, m.ID, at(i), st)
			}
			got, err := d.DownSince(context.Background(), m.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestOutages(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }
	const (
		U = StatusUp
		D = StatusDown
		P = StatusPending
	)

	type span struct{ start, end int } // minutes; end -1 = ongoing
	cases := []struct {
		name  string
		beats []Status // one per minute from base
		since int      // minutes; -1 = no bound
		limit int
		want  []span // newest first
	}{
		{"no heartbeats", nil, -1, 10, nil},
		{"never down", []Status{U, P, U}, -1, 10, nil},
		{"pending does not end an outage", []Status{U, D, P, D, U}, -1, 10, []span{{1, 4}}},
		{"ongoing", []Status{U, D, D}, -1, 10, []span{{1, -1}}},
		{"two, newest first", []Status{D, U, D, U}, -1, 10, []span{{2, 3}, {0, 1}}},
		{"limit", []Status{D, U, D, U}, -1, 1, []span{{2, 3}}},
		{"since skips an outage that started before it", []Status{D, D, U, D}, 1, 10, []span{{3, -1}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := openTemp(t)
			m := newMonitor(t, d, true)
			for i, st := range c.beats {
				beat(d, t, m.ID, at(i), st)
			}
			since := time.Time{}
			if c.since >= 0 {
				since = at(c.since)
			}
			got, err := d.Outages(context.Background(), m.ID, since, c.limit)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %d outages %+v, want %d", len(got), got, len(c.want))
			}
			for i, w := range c.want {
				ended := got[i].End != nil
				if !got[i].Start.Equal(at(w.start)) || ended != (w.end >= 0) || (ended && !got[i].End.Equal(at(w.end))) {
					t.Errorf("outage %d = %v to %v, want minute %d to %d", i, got[i].Start, got[i].End, w.start, w.end)
				}
			}
		})
	}
}

func TestPruneHeartbeats(t *testing.T) {
	d := openTemp(t)
	a := newMonitor(t, d, true)
	b := newMonitor(t, d, false)
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// More old rows than one batch, so the batch loop runs more than once.
	tx, _ := d.Begin()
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
	d.QueryRow("SELECT count(*) FROM heartbeat").Scan(&left)
	if left != 2 {
		t.Fatalf("%d rows left, want 2", left)
	}
}

func TestStatusText(t *testing.T) {
	for _, st := range []Status{StatusDown, StatusUp, StatusPending} {
		text, _ := st.MarshalText()
		var back Status
		if err := back.UnmarshalText(text); err != nil || back != st {
			t.Errorf("%v: round trip gave %v, %v", st, back, err)
		}
	}
	var s Status
	if err := s.UnmarshalText([]byte("sideways")); err == nil {
		t.Error("unknown status accepted")
	}
}

func TestSessions(t *testing.T) {
	d := openTemp(t)
	ctx := context.Background()
	u, err := d.CreateFirstUser(ctx, "admin", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CreateFirstUser(ctx, "second", "hash"); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second user: err = %v, want ErrSetupDone", err)
	}

	if err := d.CreateSession(ctx, "expired", u.ID, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SessionUser(ctx, "expired"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session: err = %v, want ErrNotFound", err)
	}
	if err := d.CreateSession(ctx, "live", u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	d.QueryRow("SELECT count(*) FROM session").Scan(&n)
	if n != 1 {
		t.Fatalf("%d sessions stored, want 1 (the expired one is cleaned up)", n)
	}
	if got, err := d.SessionUser(ctx, "live"); err != nil || got.Username != "admin" {
		t.Fatalf("live session: %+v, %v", got, err)
	}
}

func TestTouchAPIKeyWritesAtMostOncePerMinute(t *testing.T) {
	d := openTemp(t)
	ctx := context.Background()
	k, err := d.CreateAPIKey(ctx, APIKey{Name: "k", Prefix: "abcd1234", KeyHash: "h", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * time.Second).Unix()
	d.Exec("UPDATE api_key SET last_used_at = ? WHERE id = ?", old, k.ID)
	if err := d.TouchAPIKey(ctx, k.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := d.APIKeyByPrefix(ctx, "abcd1234")
	if got.LastUsedAt.Unix() != old {
		t.Fatalf("last_used_at changed after 30 s: %v", got.LastUsedAt)
	}
}
