package check

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// fakeChecker returns scripted results in order, then repeats the last one.
type fakeChecker struct {
	mu      sync.Mutex
	results []Result
	calls   int
}

func (f *fakeChecker) Check(context.Context, db.Monitor) Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := min(f.calls, len(f.results)-1)
	f.calls++
	return f.results[i]
}

// blockingChecker waits until its context ends.
type blockingChecker struct{}

func (blockingChecker) Check(ctx context.Context, _ db.Monitor) Result {
	<-ctx.Done()
	return Result{Message: ctx.Err().Error()}
}

var (
	pass = Result{OK: true, Latency: 12 * time.Millisecond, Message: "200 OK"}
	miss = Result{Message: "connection refused"}
)

type harness struct {
	db     *db.DB
	sched  *Scheduler
	fake   *fakeChecker
	events chan Event
}

func newHarness(t *testing.T, results ...Result) *harness {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{db: d, fake: &fakeChecker{results: results}, events: make(chan Event, 10)}
	h.sched = New(d, Options{
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Checkers: map[string]Checker{db.TypeHTTP: h.fake, db.TypeTCP: blockingChecker{}},
		OnEvent:  func(e Event) { h.events <- e },
		// Cleanup runs too, so every test checks that Stop waits for it.
		RetentionDays: 90,
	})
	h.sched.startJitter = 0
	t.Cleanup(func() {
		h.sched.Stop()
		d.Close()
	})
	return h
}

func (h *harness) monitor(t *testing.T, active bool) db.Monitor {
	t.Helper()
	m, err := h.db.CreateMonitor(context.Background(), db.Monitor{
		Name: "NAS", Type: db.TypeHTTP, Target: "http://nas.lan",
		Interval: time.Minute, Timeout: 10 * time.Second, Retries: 1, Active: active,
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (h *harness) waitEvent(t *testing.T) Event {
	t.Helper()
	select {
	case e := <-h.events:
		return e
	case <-time.After(3 * time.Second):
		t.Fatal("no event within 3s")
		return Event{}
	}
}

// waitBeats waits until monitor id has n heartbeats in memory.
func (h *harness) waitBeats(t *testing.T, id int64, n int) []db.Heartbeat {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if beats := h.sched.Recent(time.Time{})[id]; len(beats) >= n {
			return beats
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("monitor %d: fewer than %d heartbeats after 3s", id, n)
	return nil
}

func TestCheckOnceFollowsRetryRules(t *testing.T) {
	h := newHarness(t, miss, miss, miss, pass)
	m := h.monitor(t, true)
	ctx := context.Background()

	st := initialState
	var downSince time.Time
	var statuses []db.Status
	for range 4 {
		st, downSince = h.sched.checkOnce(ctx, &m, st, downSince)
		statuses = append(statuses, st.status)
	}

	want := []db.Status{db.StatusPending, db.StatusDown, db.StatusDown, db.StatusUp}
	for i := range want {
		if statuses[i] != want[i] {
			t.Fatalf("statuses = %v, want %v", statuses, want)
		}
	}

	down := h.waitEvent(t)
	if down.Kind != EventDown || down.Heartbeat.Message != "connection refused" {
		t.Fatalf("first event = %+v", down)
	}
	up := h.waitEvent(t)
	if up.Kind != EventUp || !up.DownSince.Equal(down.DownSince) {
		t.Fatalf("second event = %+v (down since %v)", up, down.DownSince)
	}
	if !downSince.IsZero() {
		t.Fatalf("downSince = %v after recovery, want zero", downSince)
	}

	stored, err := h.db.RecentHeartbeats(ctx, m.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 4 || stored[1].FailCount != 2 || stored[3].FailCount != 0 {
		t.Fatalf("stored heartbeats = %+v", stored)
	}
	if stored[3].LatencyMs == nil || *stored[3].LatencyMs != 12 || stored[0].LatencyMs != nil {
		t.Fatalf("latency: up=%v down=%v, want 12 and nil", stored[3].LatencyMs, stored[0].LatencyMs)
	}
	if len(h.sched.Recent(time.Time{})[m.ID]) != 4 {
		t.Fatal("in-memory history does not match the database")
	}
}

func TestRestartContinuesOutage(t *testing.T) {
	h := newHarness(t, pass)
	m := h.monitor(t, true)

	// A previous run left the monitor DOWN since 2 minutes ago.
	now := time.Now().UTC().Truncate(time.Second)
	for i, st := range []db.Status{db.StatusUp, db.StatusPending, db.StatusDown, db.StatusDown} {
		hb := db.Heartbeat{MonitorID: m.ID, Time: now.Add(time.Duration(i-4) * time.Minute), Status: st, FailCount: i}
		if err := h.db.InsertHeartbeat(context.Background(), hb); err != nil {
			t.Fatal(err)
		}
	}

	if err := h.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	e := h.waitEvent(t)
	if e.Kind != EventUp || !e.DownSince.Equal(now.Add(-2*time.Minute)) {
		t.Fatalf("event = %v down since %v, want up with down since %v", e.Kind, e.DownSince, now.Add(-2*time.Minute))
	}
	if beats := h.waitBeats(t, m.ID, 5); beats[0].Status != db.StatusUp {
		t.Fatal("history was not loaded from the database")
	}
}

func TestRestartKeepsRetryCount(t *testing.T) {
	h := newHarness(t, miss)
	m := h.monitor(t, true) // retries = 1
	hb := db.Heartbeat{MonitorID: m.ID, Time: time.Now().Add(-time.Minute), Status: db.StatusPending, FailCount: 1}
	if err := h.db.InsertHeartbeat(context.Background(), hb); err != nil {
		t.Fatal(err)
	}

	if err := h.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e := h.waitEvent(t); e.Kind != EventDown {
		t.Fatalf("event = %v, want down on the first failure after restart", e.Kind)
	}
}

func TestSetPauseAndRemove(t *testing.T) {
	h := newHarness(t, pass)
	if err := h.sched.Set(db.Monitor{}); err == nil {
		t.Fatal("Set before Start: want error")
	}
	if err := h.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	m := h.monitor(t, true)
	if err := h.sched.Set(m); err != nil {
		t.Fatal(err)
	}
	h.waitBeats(t, m.ID, 1)

	m.Active = false
	if err := h.sched.Set(m); err != nil {
		t.Fatal(err)
	}
	if len(h.sched.running) != 0 {
		t.Fatal("paused monitor still has a runner")
	}
	if len(h.sched.Recent(time.Time{})[m.ID]) != 1 {
		t.Fatal("pause dropped the heartbeat history")
	}

	h.sched.Remove(m.ID)
	if len(h.sched.Recent(time.Time{})) != 0 {
		t.Fatal("Remove kept the heartbeat history")
	}
}

func TestStartSkipsPausedMonitors(t *testing.T) {
	h := newHarness(t, pass)
	active := h.monitor(t, true)
	h.monitor(t, false)
	if err := h.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.sched.running) != 1 || h.sched.running[active.ID] == nil {
		t.Fatalf("runners = %v, want only monitor %d", h.sched.running, active.ID)
	}
	if err := h.sched.Start(context.Background()); err == nil {
		t.Fatal("second Start: want error")
	}
}

func TestRecentSince(t *testing.T) {
	h := newHarness(t)
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range 3 {
		h.sched.remember(context.Background(), db.Heartbeat{MonitorID: 1, Time: t0.Add(time.Duration(i) * time.Minute)})
	}
	if got := h.sched.Recent(t0.Add(time.Minute))[1]; len(got) != 1 || !got[0].Time.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("Recent(since) = %+v, want only the newest beat", got)
	}
	if got := h.sched.Recent(t0.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("Recent(future) = %+v, want empty", got)
	}
	if got := h.sched.Latest()[1]; !got.Time.Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("Latest = %+v, want the newest beat", got)
	}
}

func TestHistoryIsCapped(t *testing.T) {
	h := newHarness(t)
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range historySize + 5 {
		h.sched.remember(context.Background(), db.Heartbeat{MonitorID: 1, Time: t0.Add(time.Duration(i) * time.Second)})
	}
	beats := h.sched.Recent(time.Time{})[1]
	if len(beats) != historySize || !beats[0].Time.Equal(t0.Add(5*time.Second)) {
		t.Fatalf("len = %d, first = %v; want the newest %d", len(beats), beats[0].Time, historySize)
	}
}

func TestTimeoutMessage(t *testing.T) {
	h := newHarness(t)
	m := db.Monitor{Type: db.TypeTCP, Timeout: 50 * time.Millisecond}
	if res := h.sched.runChecker(context.Background(), m); res.OK || res.Message != "timed out after 50ms" {
		t.Fatalf("got %+v", res)
	}
	m.Type = "smtp"
	if res := h.sched.runChecker(context.Background(), m); res.OK || res.Message != `unknown monitor type "smtp"` {
		t.Fatalf("got %+v", res)
	}
}

func TestCertExpirySaved(t *testing.T) {
	expires := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	h := newHarness(t, Result{OK: true, CertExpiresAt: &expires})
	m := h.monitor(t, true)

	h.sched.checkOnce(context.Background(), &m, initialState, time.Time{})
	got, err := h.db.GetMonitor(context.Background(), m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CertExpiresAt == nil || !got.CertExpiresAt.Equal(expires) {
		t.Fatalf("stored expiry = %v, want %v", got.CertExpiresAt, expires)
	}
}

func TestStopDuringCheckRecordsNothing(t *testing.T) {
	h := newHarness(t)
	if err := h.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	m, err := h.db.CreateMonitor(context.Background(), db.Monitor{
		Name: "slow", Type: db.TypeTCP, Target: "x:1",
		Interval: time.Minute, Timeout: 30 * time.Second, Active: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.sched.Set(m); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // let the check start and block

	done := make(chan struct{})
	go func() { h.sched.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not interrupt a running check")
	}
	if beats, _ := h.db.RecentHeartbeats(context.Background(), m.ID, 10); len(beats) != 0 {
		t.Fatalf("a cancelled check was stored: %+v", beats)
	}
}

func TestRemovedMonitorStaysRemoved(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // like a goroutine whose monitor was removed mid-check
	h.sched.remember(ctx, db.Heartbeat{MonitorID: 7})
	if len(h.sched.Recent(time.Time{})) != 0 {
		t.Fatal("a stopped monitor added a heartbeat to the history")
	}
}
