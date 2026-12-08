package db

import (
	"context"
	"errors"
	"testing"
	"time"
)

func newMonitor(t *testing.T, database *DB, active bool) Monitor {
	t.Helper()
	monitor, err := database.CreateMonitor(context.Background(), Monitor{
		Name: "NAS", Type: TypeHTTP, Target: "https://nas.lan",
		Interval: time.Minute, Timeout: 10 * time.Second, Retries: 2,
		Keyword: "OK", Active: active,
	})
	if err != nil {
		t.Fatalf("CreateMonitor: %v", err)
	}
	return monitor
}

func beat(database *DB, t *testing.T, id int64, at time.Time, status Status) {
	t.Helper()
	if err := database.InsertHeartbeat(context.Background(), Heartbeat{MonitorID: id, Time: at, Status: status}); err != nil {
		t.Fatalf("InsertHeartbeat: %v", err)
	}
}

func TestMonitorRoundTrip(t *testing.T) {
	database := openTemp(t)
	ctx := context.Background()
	monitor := newMonitor(t, database, true)
	paused := newMonitor(t, database, false)

	got, err := database.GetMonitor(ctx, monitor.ID)
	if err != nil {
		t.Fatalf("GetMonitor: %v", err)
	}
	if got.Name != "NAS" || got.Interval != time.Minute || got.Timeout != 10*time.Second ||
		got.Retries != 2 || got.Keyword != "OK" || !got.Active || got.CertExpiresAt != nil {
		t.Fatalf("GetMonitor = %+v", got)
	}

	expires := time.Date(2027, 2, 14, 0, 0, 0, 0, time.UTC)
	if err := database.SetCert(ctx, monitor.ID, expires, 7); err != nil {
		t.Fatal(err)
	}
	got, _ = database.GetMonitor(ctx, monitor.ID)
	if got.CertExpiresAt == nil || !got.CertExpiresAt.Equal(expires) || got.CertLastAlertDays != 7 {
		t.Fatalf("certificate = %v, %d days; want %v, 7 days", got.CertExpiresAt, got.CertLastAlertDays, expires)
	}

	edit := got
	edit.Name, edit.CertExpiresAt, edit.CertLastAlertDays = "NAS 2", nil, 0
	if got, err = database.UpdateMonitor(ctx, edit); err != nil || got.CertExpiresAt == nil || got.CertLastAlertDays != 7 {
		t.Fatalf("rename: %v, certificate = %v, %d days; want kept", err, got.CertExpiresAt, got.CertLastAlertDays)
	}
	edit.Target = "https://other.lan"
	if got, err = database.UpdateMonitor(ctx, edit); err != nil || got.CertExpiresAt != nil || got.CertLastAlertDays != 0 {
		t.Fatalf("new target: %v, certificate = %v, %d days; want cleared", err, got.CertExpiresAt, got.CertLastAlertDays)
	}
	if err := database.SetCert(ctx, 999, expires, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetCert(999) err = %v, want ErrNotFound", err)
	}

	active, err := database.ListActiveMonitors(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || active[0].ID != monitor.ID {
		t.Fatalf("ListActiveMonitors = %+v, want only monitor %d (not paused %d)", active, monitor.ID, paused.ID)
	}

	if _, err := database.GetMonitor(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetMonitor(999) err = %v, want ErrNotFound", err)
	}
}

func TestRecentHeartbeats(t *testing.T) {
	database := openTemp(t)
	monitor := newMonitor(t, database, true)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	latency := int64(42)
	for index := range 5 {
		heartbeat := Heartbeat{MonitorID: monitor.ID, Time: base.Add(time.Duration(index) * time.Minute), Status: StatusUp, Message: "200 OK"}
		if index == 4 {
			heartbeat.LatencyMs = &latency
		}
		if err := database.InsertHeartbeat(context.Background(), heartbeat); err != nil {
			t.Fatal(err)
		}
	}

	got, err := database.RecentHeartbeats(context.Background(), monitor.ID, 3)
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
	at := func(minute int) time.Time { return base.Add(time.Duration(minute) * time.Minute) }

	cases := []struct {
		name  string
		beats []Status
		want  time.Time
	}{
		{"no heartbeats", nil, time.Time{}},
		{"down from the start", []Status{StatusDown, StatusDown}, at(0)},
		{"down after up and pending", []Status{StatusUp, StatusPending, StatusDown, StatusDown}, at(2)},
		{"second outage", []Status{StatusDown, StatusUp, StatusPending, StatusDown}, at(3)},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			database := openTemp(t)
			monitor := newMonitor(t, database, true)
			for index, status := range test.beats {
				beat(database, t, monitor.ID, at(index), status)
			}
			got, err := database.DownSince(context.Background(), monitor.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !got.Equal(test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestOutages(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	at := func(minute int) time.Time { return base.Add(time.Duration(minute) * time.Minute) }
	const (
		up      = StatusUp
		down    = StatusDown
		pending = StatusPending
	)

	type span struct{ start, end int }
	cases := []struct {
		name  string
		beats []Status
		since int
		limit int
		want  []span
	}{
		{"no heartbeats", nil, -1, 10, nil},
		{"never down", []Status{up, pending, up}, -1, 10, nil},
		{"pending does not end an outage", []Status{up, down, pending, down, up}, -1, 10, []span{{1, 4}}},
		{"ongoing", []Status{up, down, down}, -1, 10, []span{{1, -1}}},
		{"two, newest first", []Status{down, up, down, up}, -1, 10, []span{{2, 3}, {0, 1}}},
		{"limit", []Status{down, up, down, up}, -1, 1, []span{{2, 3}}},
		{"since skips an outage that started before it", []Status{down, down, up, down}, 1, 10, []span{{3, -1}}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			database := openTemp(t)
			monitor := newMonitor(t, database, true)
			for index, status := range test.beats {
				beat(database, t, monitor.ID, at(index), status)
			}
			since := time.Time{}
			if test.since >= 0 {
				since = at(test.since)
			}
			got, err := database.Outages(context.Background(), monitor.ID, since, test.limit)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(test.want) {
				t.Fatalf("got %d outages %+v, want %d", len(got), got, len(test.want))
			}
			for index, want := range test.want {
				ended := got[index].End != nil
				if !got[index].Start.Equal(at(want.start)) || ended != (want.end >= 0) || (ended && !got[index].End.Equal(at(want.end))) {
					t.Errorf("outage %d = %v to %v, want minute %d to %d", index, got[index].Start, got[index].End, want.start, want.end)
				}
			}
		})
	}
}

func TestPruneHeartbeats(t *testing.T) {
	database := openTemp(t)
	active := newMonitor(t, database, true)
	paused := newMonitor(t, database, false)
	cutoff := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	tx, _ := database.Begin()
	for index := range pruneBatchSize + 10 {
		tx.Exec("INSERT INTO heartbeat (monitor_id, time, status) VALUES (?, ?, 1)", active.ID, cutoff.Unix()-int64(index)-1)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	beat(database, t, active.ID, cutoff, StatusUp)
	beat(database, t, paused.ID, cutoff.Add(-time.Hour), StatusUp)
	beat(database, t, paused.ID, cutoff.Add(time.Hour), StatusUp)

	count, err := database.PruneHeartbeats(context.Background(), cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if count != pruneBatchSize+11 {
		t.Fatalf("deleted %d rows, want %d", count, pruneBatchSize+11)
	}
	var left int
	database.QueryRow("SELECT count(*) FROM heartbeat").Scan(&left)
	if left != 2 {
		t.Fatalf("%d rows left, want 2", left)
	}
}

func TestStatusText(t *testing.T) {
	for _, status := range []Status{StatusDown, StatusUp, StatusPending} {
		text, _ := status.MarshalText()
		var decoded Status
		if err := decoded.UnmarshalText(text); err != nil || decoded != status {
			t.Errorf("%v: round trip gave %v, %v", status, decoded, err)
		}
	}
	var status Status
	if err := status.UnmarshalText([]byte("sideways")); err == nil {
		t.Error("unknown status accepted")
	}
}

func TestSessions(t *testing.T) {
	database := openTemp(t)
	ctx := context.Background()
	user, err := database.CreateFirstUser(ctx, "admin", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.CreateFirstUser(ctx, "second", "hash"); !errors.Is(err, ErrSetupDone) {
		t.Fatalf("second user: err = %v, want ErrSetupDone", err)
	}

	if err := database.CreateSession(ctx, "expired", user.ID, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := database.SessionUser(ctx, "expired"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session: err = %v, want ErrNotFound", err)
	}
	if err := database.CreateSession(ctx, "live", user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var count int
	database.QueryRow("SELECT count(*) FROM session").Scan(&count)
	if count != 1 {
		t.Fatalf("%d sessions stored, want 1 (the expired one is cleaned up)", count)
	}
	if got, err := database.SessionUser(ctx, "live"); err != nil || got.Username != "admin" {
		t.Fatalf("live session: %+v, %v", got, err)
	}
}

func TestTouchAPIKeyWritesAtMostOncePerMinute(t *testing.T) {
	database := openTemp(t)
	ctx := context.Background()
	key, err := database.CreateAPIKey(ctx, APIKey{Name: "k", Prefix: "abcd1234", KeyHash: "h", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * time.Second).Unix()
	database.Exec("UPDATE api_key SET last_used_at = ? WHERE id = ?", old, key.ID)
	if err := database.TouchAPIKey(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := database.APIKeyByPrefix(ctx, "abcd1234")
	if got.LastUsedAt.Unix() != old {
		t.Fatalf("last_used_at changed after 30 s: %v", got.LastUsedAt)
	}
}

func TestResetPassword(t *testing.T) {
	ctx := context.Background()
	database := openTemp(t)

	if _, err := database.ResetPassword(ctx, "new-hash"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no user: err = %v, want ErrNotFound", err)
	}

	user, err := database.CreateFirstUser(ctx, "admin", "old-hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.CreateSession(ctx, "token", user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	username, err := database.ResetPassword(ctx, "new-hash")
	if err != nil || username != "admin" {
		t.Fatalf("ResetPassword = %q, %v", username, err)
	}
	if user, _ := database.UserByName(ctx, "admin"); user.PasswordHash != "new-hash" {
		t.Errorf("password hash = %q, want new-hash", user.PasswordHash)
	}
	if _, err := database.SessionUser(ctx, "token"); !errors.Is(err, ErrNotFound) {
		t.Errorf("old session: err = %v, want ErrNotFound", err)
	}
}
