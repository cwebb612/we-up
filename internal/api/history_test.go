package api

import (
	"context"
	"testing"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// addBeats stores heartbeats for a monitor, one minute apart, ending at end.
func addBeats(t *testing.T, a *testAPI, id int64, end time.Time, statuses ...db.Status) {
	t.Helper()
	for i, st := range statuses {
		lat := int64(10 * (i + 1))
		hb := db.Heartbeat{MonitorID: id, Time: end.Add(time.Duration(i-len(statuses)+1) * time.Minute), Status: st, Message: st.String()}
		if st == db.StatusUp {
			hb.LatencyMs = &lat
		}
		if err := a.db.InsertHeartbeat(context.Background(), hb); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMonitorHeartbeats(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()
	m := a.createMonitor(cookie, map[string]any{"name": "x", "type": "ping", "target": "x.lan"})
	end := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	addBeats(t, a, m.ID, end, db.StatusUp, db.StatusUp, db.StatusDown, db.StatusUp)
	path := "/api/v1/monitors/" + itoa(m.ID) + "/heartbeats"

	beats := expect[[]heartbeatJSON](t, a.do("GET", path+"?limit=2", nil, session(cookie)), 200)
	if len(beats) != 2 || !beats[1].Time.Equal(end) || beats[0].Status != db.StatusDown {
		t.Fatalf("?limit=2 = %+v, want the 2 newest, oldest first", beats)
	}

	beats = expect[[]heartbeatJSON](t, a.do("GET", path+"?since=2026-12-07T11:58:00Z&until=2026-12-07T11:59:00Z", nil, session(cookie)), 200)
	if len(beats) != 2 {
		t.Fatalf("since/until = %+v, want 2 beats", beats)
	}

	for _, bad := range []string{"?limit=0", "?limit=1001", "?since=yesterday"} {
		if rec := a.do("GET", path+bad, nil, session(cookie)); rec.Code != 400 {
			t.Errorf("%s: %d, want 400", bad, rec.Code)
		}
	}
	if rec := a.do("GET", "/api/v1/monitors/999/heartbeats", nil, session(cookie)); rec.Code != 404 {
		t.Errorf("missing monitor: %d, want 404", rec.Code)
	}
}

func TestMonitorStats(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()
	m := a.createMonitor(cookie, map[string]any{"name": "x", "type": "ping", "target": "x.lan"})
	now := time.Now().UTC().Truncate(time.Second)
	// 3 UP, 1 DOWN, and 1 PENDING (not counted) in the last hour.
	addBeats(t, a, m.ID, now, db.StatusUp, db.StatusUp, db.StatusPending, db.StatusDown, db.StatusUp)
	// One old DOWN beat, inside 30 days but outside 7 days.
	if err := a.db.InsertHeartbeat(context.Background(), db.Heartbeat{MonitorID: m.ID, Time: now.Add(-10 * 24 * time.Hour), Status: db.StatusDown}); err != nil {
		t.Fatal(err)
	}

	type stats struct {
		Status    string
		Uptime    map[string]*float64
		LatencyMs map[string]*int64 `json:"latency_ms"`
	}
	got := expect[stats](t, a.do("GET", "/api/v1/monitors/"+itoa(m.ID)+"/stats", nil, session(cookie)), 200)
	if *got.Uptime["24h"] != 0.75 || *got.Uptime["7d"] != 0.75 || *got.Uptime["30d"] != 0.6 {
		t.Fatalf("uptime = 24h %v, 7d %v, 30d %v; want 0.75, 0.75, 0.6",
			*got.Uptime["24h"], *got.Uptime["7d"], *got.Uptime["30d"])
	}
	// addBeats gives beat i a latency of 10*(i+1); the UP beats are 0, 1, 4.
	if got := *got.LatencyMs["24h"]; got != 27 { // (10+20+50)/3 = 26.7
		t.Fatalf("average latency = %d, want 27", got)
	}
	if got.Status != "pending" { // the fake scheduler has no latest heartbeat
		t.Fatalf("status = %q", got.Status)
	}

	empty := a.createMonitor(cookie, map[string]any{"name": "y", "type": "ping", "target": "y.lan"})
	got = expect[stats](t, a.do("GET", "/api/v1/monitors/"+itoa(empty.ID)+"/stats", nil, session(cookie)), 200)
	if got.Uptime["24h"] != nil || got.LatencyMs["24h"] != nil {
		t.Fatalf("no data: uptime %v, latency %v; want null", got.Uptime["24h"], got.LatencyMs["24h"])
	}
}

func TestMonitorOutages(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()
	m := a.createMonitor(cookie, map[string]any{"name": "x", "type": "ping", "target": "x.lan"})
	end := time.Now().UTC().Truncate(time.Second)
	// up, [down, down], up, pending, [down ... still down]
	addBeats(t, a, m.ID, end, db.StatusUp, db.StatusDown, db.StatusDown, db.StatusUp, db.StatusPending, db.StatusDown)

	type outage struct {
		Start     time.Time
		End       *time.Time
		DurationS int64 `json:"duration_s"`
		Message   string
	}
	got := expect[[]outage](t, a.do("GET", "/api/v1/monitors/"+itoa(m.ID)+"/outages", nil, session(cookie)), 200)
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

	got = expect[[]outage](t, a.do("GET", "/api/v1/monitors/"+itoa(m.ID)+"/outages?limit=1", nil, session(cookie)), 200)
	if len(got) != 1 || got[0].End != nil {
		t.Fatalf("?limit=1 = %+v, want only the newest", got)
	}
}

func TestRecentHeartbeats(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()
	t0 := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	a.checks.recent = map[int64][]db.Heartbeat{
		3: {{MonitorID: 3, Time: t0, Status: db.StatusUp}, {MonitorID: 3, Time: t0.Add(time.Minute), Status: db.StatusDown}},
		4: {{MonitorID: 4, Time: t0, Status: db.StatusUp}},
	}

	all := expect[map[string][]heartbeatJSON](t, a.do("GET", "/api/v1/heartbeats/recent", nil, session(cookie)), 200)
	if len(all["3"]) != 2 || len(all["4"]) != 1 {
		t.Fatalf("recent = %+v", all)
	}
	newer := expect[map[string][]heartbeatJSON](t, a.do("GET", "/api/v1/heartbeats/recent?since=2026-12-07T12:00:00Z", nil, session(cookie)), 200)
	if len(newer) != 1 || len(newer["3"]) != 1 || newer["3"][0].Status != db.StatusDown {
		t.Fatalf("recent since = %+v, want only the newer beat of monitor 3", newer)
	}
}
