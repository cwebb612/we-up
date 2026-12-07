package api

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

func TestCreateMonitorDefaults(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()

	monitor := app.createMonitor(cookie, map[string]any{"name": " NAS ", "type": "http", "target": "https://nas.lan"})
	if monitor.ID == 0 || monitor.Name != "NAS" || monitor.IntervalS != 60 || monitor.TimeoutS != 10 || monitor.Retries != 2 || !monitor.Active {
		t.Fatalf("created = %+v, want defaults 60/10/2/active and a trimmed name", monitor)
	}
	if monitor.Status != "pending" || monitor.LastCheckAt != nil || monitor.Uptime24h != nil {
		t.Fatalf("new monitor: status %q, last check %v, uptime %v; want pending with no data", monitor.Status, monitor.LastCheckAt, monitor.Uptime24h)
	}
	if len(app.checks.set) != 1 || app.checks.set[0].ID != monitor.ID {
		t.Fatal("the scheduler was not told about the new monitor")
	}
}

func TestMonitorValidation(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	valid := func(changes map[string]any) map[string]any {
		body := map[string]any{"name": "m", "type": "http", "target": "https://example.com"}
		for key, value := range changes {
			body[key] = value
		}
		return body
	}

	cases := []struct {
		body map[string]any
		want string
	}{
		{valid(map[string]any{"name": ""}), "name"},
		{valid(map[string]any{"name": strings.Repeat("x", 101)}), "name"},
		{valid(map[string]any{"type": "dns"}), "type"},
		{valid(map[string]any{"target": "nas.lan"}), "http:// or https://"},
		{valid(map[string]any{"target": "ftp://nas.lan"}), "http:// or https://"},
		{valid(map[string]any{"type": "tcp", "target": "nas.lan"}), "host:port"},
		{valid(map[string]any{"type": "tcp", "target": "nas.lan:99999"}), "host:port"},
		{valid(map[string]any{"type": "tcp", "target": ":22"}), "host:port"},
		{valid(map[string]any{"type": "ping", "target": "https://nas.lan"}), "host name"},
		{valid(map[string]any{"type": "ping", "target": "nas.lan:22"}), "host name"},
		{valid(map[string]any{"interval_s": 5}), "interval_s"},
		{valid(map[string]any{"interval_s": 86401}), "interval_s"},
		{valid(map[string]any{"interval_s": 30, "timeout_s": 30}), "timeout_s"},
		{valid(map[string]any{"timeout_s": 0}), "timeout_s"},
		{valid(map[string]any{"retries": -1}), "retries"},
		{valid(map[string]any{"retries": 11}), "retries"},
	}
	for _, test := range cases {
		rec := app.do("POST", "/api/v1/monitors", test.body, session(cookie))
		if rec.Code != 400 || !strings.Contains(errorOf(t, rec), test.want) {
			t.Errorf("%v: %d %s, want 400 mentioning %q", test.body, rec.Code, rec.Body.String(), test.want)
		}
	}

	for _, ok := range []map[string]any{
		valid(map[string]any{"type": "tcp", "target": "10.0.0.5:22"}),
		valid(map[string]any{"type": "tcp", "target": "[fd00::1]:22"}),
		valid(map[string]any{"type": "ping", "target": "fd00::1"}),
		valid(map[string]any{"type": "ping", "target": "nas.lan"}),
	} {
		if rec := app.do("POST", "/api/v1/monitors", ok, session(cookie)); rec.Code != 201 {
			t.Errorf("%v: %d %s, want 201", ok, rec.Code, rec.Body.String())
		}
	}
}

func TestUpdateMonitor(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	monitor := app.createMonitor(cookie, map[string]any{"name": "Site", "type": "http", "target": "https://a.example", "keyword": "OK"})
	path := "/api/v1/monitors/" + itoa(monitor.ID)

	expires := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := app.db.SetCert(context.Background(), monitor.ID, expires, 7); err != nil {
		t.Fatal(err)
	}

	got := expect[monitorJSON](t, app.do("PATCH", path, map[string]any{"interval_s": 120}, session(cookie)), 200)
	if got.IntervalS != 120 || got.Name != "Site" || got.Keyword != "OK" || got.CertExpiresAt == nil {
		t.Fatalf("partial update = %+v, want only interval_s changed", got)
	}

	got = expect[monitorJSON](t, app.do("PATCH", path, map[string]any{"target": "https://b.example"}, session(cookie)), 200)
	stored, err := app.db.GetMonitor(context.Background(), monitor.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CertExpiresAt != nil || stored.CertLastAlertDays != 0 {
		t.Fatal("new target kept the old certificate expiry or alert")
	}

	got = expect[monitorJSON](t, app.do("PATCH", path, map[string]any{"type": "tcp", "target": "b.example:443"}, session(cookie)), 200)
	if got.Keyword != "" || got.IgnoreTLS {
		t.Fatalf("http-only fields kept on a tcp monitor: %+v", got)
	}

	got = expect[monitorJSON](t, app.do("PATCH", path, map[string]any{"active": false}, session(cookie)), 200)
	if got.Status != "paused" {
		t.Fatalf("status after pause = %q", got.Status)
	}
	if last := app.checks.set[len(app.checks.set)-1]; last.Active {
		t.Fatal("the scheduler was not told about the pause")
	}

	if rec := app.do("PATCH", path, map[string]any{"interval_s": 1}, session(cookie)); rec.Code != 400 {
		t.Fatalf("invalid patch: %d, want 400", rec.Code)
	}
	if rec := app.do("PATCH", "/api/v1/monitors/999", map[string]any{"name": "x"}, session(cookie)); rec.Code != 404 {
		t.Fatalf("missing monitor: %d, want 404", rec.Code)
	}
}

func TestDeleteMonitor(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	monitor := app.createMonitor(cookie, map[string]any{"name": "x", "type": "ping", "target": "x.lan"})
	path := "/api/v1/monitors/" + itoa(monitor.ID)

	if rec := app.do("DELETE", path, nil, session(cookie)); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if len(app.checks.removed) != 1 || app.checks.removed[0] != monitor.ID {
		t.Fatal("the scheduler was not told about the delete")
	}
	if rec := app.do("GET", path, nil, session(cookie)); rec.Code != 404 || errorOf(t, rec) != "monitor "+itoa(monitor.ID)+" not found" {
		t.Fatalf("get deleted: %d %s", rec.Code, rec.Body.String())
	}
	if rec := app.do("DELETE", path, nil, session(cookie)); rec.Code != 404 {
		t.Fatalf("delete again: %d, want 404", rec.Code)
	}
	if rec := app.do("GET", "/api/v1/monitors/abc", nil, session(cookie)); rec.Code != 400 {
		t.Fatalf("bad id: %d, want 400", rec.Code)
	}
}

func TestListMonitorsAndSummary(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	up := app.createMonitor(cookie, map[string]any{"name": "b-up", "type": "ping", "target": "a.lan"})
	down := app.createMonitor(cookie, map[string]any{"name": "A-down", "type": "ping", "target": "b.lan"})
	app.createMonitor(cookie, map[string]any{"name": "c-new", "type": "ping", "target": "c.lan"})
	app.createMonitor(cookie, map[string]any{"name": "d-paused", "type": "ping", "target": "d.lan", "active": false})

	latency := int64(7)
	now := time.Now().UTC().Truncate(time.Second)
	app.checks.latest[up.ID] = db.Heartbeat{MonitorID: up.ID, Time: now, Status: db.StatusUp, LatencyMs: &latency, Message: "3/3 replies"}
	app.checks.latest[down.ID] = db.Heartbeat{MonitorID: down.ID, Time: now, Status: db.StatusDown, Message: "no reply (0/3)"}

	list := expect[[]monitorJSON](t, app.do("GET", "/api/v1/monitors", nil, session(cookie)), 200)
	var names, statuses []string
	for _, monitor := range list {
		names = append(names, monitor.Name)
		statuses = append(statuses, monitor.Status)
	}
	if strings.Join(names, ",") != "A-down,b-up,c-new,d-paused" {
		t.Fatalf("order = %v, want by name, ignoring case", names)
	}
	if strings.Join(statuses, ",") != "down,up,pending,paused" {
		t.Fatalf("statuses = %v", statuses)
	}
	if list[1].LatencyMs == nil || *list[1].LatencyMs != 7 || list[1].Message != "3/3 replies" || !list[1].LastCheckAt.Equal(now) {
		t.Fatalf("up monitor = %+v, want the latest heartbeat's data", list[1])
	}

	sum := expect[map[string]int](t, app.do("GET", "/api/v1/summary", nil, session(cookie)), 200)
	want := map[string]int{"up": 1, "down": 1, "pending": 1, "paused": 1, "total": 4}
	for key, value := range want {
		if sum[key] != value {
			t.Fatalf("summary = %v, want %v", sum, want)
		}
	}
}
