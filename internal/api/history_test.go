package api

import (
	"context"
	"testing"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

func addBeats(t *testing.T, app *testAPI, id int64, end time.Time, statuses ...db.Status) {
	t.Helper()
	for index, status := range statuses {
		latency := int64(10 * (index + 1))
		heartbeat := db.Heartbeat{MonitorID: id, Time: end.Add(time.Duration(index-len(statuses)+1) * time.Minute), Status: status, Message: status.String()}
		if status == db.StatusUp {
			heartbeat.LatencyMs = &latency
		}
		if err := app.db.InsertHeartbeat(context.Background(), heartbeat); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMonitorHeartbeats(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	monitor := app.createMonitor(cookie, map[string]any{"name": "x", "type": "ping", "target": "x.lan"})
	end := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	addBeats(t, app, monitor.ID, end, db.StatusUp, db.StatusUp, db.StatusDown, db.StatusUp)
	path := "/api/v1/monitors/" + itoa(monitor.ID) + "/heartbeats"

	beats := expect[[]heartbeatJSON](t, app.do("GET", path+"?limit=2", nil, session(cookie)), 200)
	if len(beats) != 2 || !beats[1].Time.Equal(end) || beats[0].Status != db.StatusDown {
		t.Fatalf("?limit=2 = %+v, want the 2 newest, oldest first", beats)
	}

	beats = expect[[]heartbeatJSON](t, app.do("GET", path+"?since=2026-12-07T11:58:00Z&until=2026-12-07T11:59:00Z", nil, session(cookie)), 200)
	if len(beats) != 2 {
		t.Fatalf("since/until = %+v, want 2 beats", beats)
	}

	for _, bad := range []string{"?limit=0", "?limit=1001", "?since=yesterday"} {
		if rec := app.do("GET", path+bad, nil, session(cookie)); rec.Code != 400 {
			t.Errorf("%s: %d, want 400", bad, rec.Code)
		}
	}
	if rec := app.do("GET", "/api/v1/monitors/999/heartbeats", nil, session(cookie)); rec.Code != 404 {
		t.Errorf("missing monitor: %d, want 404", rec.Code)
	}
}

func TestMonitorStats(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	monitor := app.createMonitor(cookie, map[string]any{"name": "x", "type": "ping", "target": "x.lan"})
	now := time.Now().UTC().Truncate(time.Second)

	addBeats(t, app, monitor.ID, now, db.StatusUp, db.StatusUp, db.StatusPending, db.StatusDown, db.StatusUp)

	if err := app.db.InsertHeartbeat(context.Background(), db.Heartbeat{MonitorID: monitor.ID, Time: now.Add(-10 * 24 * time.Hour), Status: db.StatusDown}); err != nil {
		t.Fatal(err)
	}

	type stats struct {
		Status    string
		Uptime    map[string]*float64
		LatencyMs map[string]*int64 `json:"latency_ms"`
	}
	got := expect[stats](t, app.do("GET", "/api/v1/monitors/"+itoa(monitor.ID)+"/stats", nil, session(cookie)), 200)
	if *got.Uptime["24h"] != 0.75 || *got.Uptime["7d"] != 0.75 || *got.Uptime["30d"] != 0.6 {
		t.Fatalf("uptime = 24h %v, 7d %v, 30d %v; want 0.75, 0.75, 0.6",
			*got.Uptime["24h"], *got.Uptime["7d"], *got.Uptime["30d"])
	}

	if got := *got.LatencyMs["24h"]; got != 27 {
		t.Fatalf("average latency = %d, want 27", got)
	}
	if got.Status != "pending" {
		t.Fatalf("status = %q", got.Status)
	}

	empty := app.createMonitor(cookie, map[string]any{"name": "y", "type": "ping", "target": "y.lan"})
	got = expect[stats](t, app.do("GET", "/api/v1/monitors/"+itoa(empty.ID)+"/stats", nil, session(cookie)), 200)
	if got.Uptime["24h"] != nil || got.LatencyMs["24h"] != nil {
		t.Fatalf("no data: uptime %v, latency %v; want null", got.Uptime["24h"], got.LatencyMs["24h"])
	}
}

func TestMonitorLatency(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	monitor := app.createMonitor(cookie, map[string]any{"name": "x", "type": "ping", "target": "x.lan"})
	path := "/api/v1/monitors/" + itoa(monitor.ID) + "/latency"

	base := time.Now().UTC().Truncate(10 * time.Minute).Add(-time.Hour)
	for _, beat := range []struct {
		after   time.Duration
		status  db.Status
		latency int64
	}{
		{0, db.StatusUp, 10},
		{time.Minute, db.StatusUp, 21},
		{2 * time.Minute, db.StatusDown, 999},
		{11 * time.Minute, db.StatusUp, 40},
	} {
		heartbeat := db.Heartbeat{MonitorID: monitor.ID, Time: base.Add(beat.after), Status: beat.status, LatencyMs: &beat.latency}
		if err := app.db.InsertHeartbeat(context.Background(), heartbeat); err != nil {
			t.Fatal(err)
		}
	}

	got := expect[[]latencyPointJSON](t, app.do("GET", path, nil, session(cookie)), 200)
	want := []latencyPointJSON{{base, 16}, {base.Add(10 * time.Minute), 40}}
	if len(got) != len(want) || !got[0].Time.Equal(want[0].Time) || got[0].LatencyMs != 16 ||
		!got[1].Time.Equal(want[1].Time) || got[1].LatencyMs != 40 {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	for _, window := range []string{"7d", "30d", "90d"} {
		got := expect[[]latencyPointJSON](t, app.do("GET", path+"?window="+window, nil, session(cookie)), 200)
		if len(got) == 0 || len(got) > 2 {
			t.Fatalf("%s: got %+v, want 1 or 2 points", window, got)
		}
	}
	if response := app.do("GET", path+"?window=1y", nil, session(cookie)); response.Code != 400 {
		t.Fatalf("bad window: %d, want 400", response.Code)
	}
}

func TestMonitorOutages(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	monitor := app.createMonitor(cookie, map[string]any{"name": "x", "type": "ping", "target": "x.lan"})
	end := time.Now().UTC().Truncate(time.Second)

	addBeats(t, app, monitor.ID, end, db.StatusUp, db.StatusDown, db.StatusDown, db.StatusUp, db.StatusPending, db.StatusDown)

	type outage struct {
		Start     time.Time
		End       *time.Time
		DurationS int64 `json:"duration_s"`
		Message   string
	}
	got := expect[[]outage](t, app.do("GET", "/api/v1/monitors/"+itoa(monitor.ID)+"/outages", nil, session(cookie)), 200)
	if len(got) != 2 {
		t.Fatalf("outages = %+v, want 2", got)
	}
	ongoing, first := got[0], got[1]
	if ongoing.End != nil || !ongoing.Start.Equal(end) || ongoing.Message != "down" {
		t.Fatalf("newest outage = %+v, want ongoing since %v", ongoing, end)
	}
	if first.End == nil || first.DurationS != 120 || !first.Start.Equal(end.Add(-4*time.Minute)) {
		t.Fatalf("first outage = %+v, want 2 minutes long from %v", first, end.Add(-4*time.Minute))
	}

	got = expect[[]outage](t, app.do("GET", "/api/v1/monitors/"+itoa(monitor.ID)+"/outages?limit=1", nil, session(cookie)), 200)
	if len(got) != 1 || got[0].End != nil {
		t.Fatalf("?limit=1 = %+v, want only the newest", got)
	}
}

func TestRecentHeartbeats(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	app.checks.recent = map[int64][]db.Heartbeat{
		3: {{MonitorID: 3, Time: start, Status: db.StatusUp}, {MonitorID: 3, Time: start.Add(time.Minute), Status: db.StatusDown}},
		4: {{MonitorID: 4, Time: start, Status: db.StatusUp}},
	}

	all := expect[map[string][]heartbeatJSON](t, app.do("GET", "/api/v1/heartbeats/recent", nil, session(cookie)), 200)
	if len(all["3"]) != 2 || len(all["4"]) != 1 {
		t.Fatalf("recent = %+v", all)
	}
	newer := expect[map[string][]heartbeatJSON](t, app.do("GET", "/api/v1/heartbeats/recent?since=2026-12-07T12:00:00Z", nil, session(cookie)), 200)
	if len(newer) != 1 || len(newer["3"]) != 1 || newer["3"][0].Status != db.StatusDown {
		t.Fatalf("recent since = %+v, want only the newer beat of monitor 3", newer)
	}
}
