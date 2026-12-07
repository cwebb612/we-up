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

type fakeChecker struct {
	mu      sync.Mutex
	results []Result
	calls   int
}

func (fake *fakeChecker) Check(context.Context, db.Monitor) Result {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	index := min(fake.calls, len(fake.results)-1)
	fake.calls++
	return fake.results[index]
}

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
	database, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := &harness{db: database, fake: &fakeChecker{results: results}, events: make(chan Event, 10)}
	env.sched = New(database, Options{
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Checkers: map[string]Checker{db.TypeHTTP: env.fake, db.TypeTCP: blockingChecker{}},
		OnEvent:  func(event Event) { env.events <- event },

		RetentionDays: 90,
	})
	env.sched.startJitter = 0
	t.Cleanup(func() {
		env.sched.Stop()
		database.Close()
	})
	return env
}

func (env *harness) monitor(t *testing.T, active bool) db.Monitor {
	t.Helper()
	monitor, err := env.db.CreateMonitor(context.Background(), db.Monitor{
		Name: "NAS", Type: db.TypeHTTP, Target: "http://nas.lan",
		Interval: time.Minute, Timeout: 10 * time.Second, Retries: 1, Active: active,
	})
	if err != nil {
		t.Fatal(err)
	}
	return monitor
}

func (env *harness) waitEvent(t *testing.T) Event {
	t.Helper()
	select {
	case event := <-env.events:
		return event
	case <-time.After(3 * time.Second):
		t.Fatal("no event within 3s")
		return Event{}
	}
}

func (env *harness) waitBeats(t *testing.T, id int64, count int) []db.Heartbeat {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if beats := env.sched.Recent(time.Time{})[id]; len(beats) >= count {
			return beats
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("monitor %d: fewer than %d heartbeats after 3s", id, count)
	return nil
}

func TestCheckOnceFollowsRetryRules(t *testing.T) {
	env := newHarness(t, miss, miss, miss, pass)
	monitor := env.monitor(t, true)
	ctx := context.Background()

	current := initialState
	var downSince time.Time
	var statuses []db.Status
	for range 4 {
		current, downSince = env.sched.checkOnce(ctx, &monitor, current, downSince)
		statuses = append(statuses, current.status)
	}

	want := []db.Status{db.StatusPending, db.StatusDown, db.StatusDown, db.StatusUp}
	for index := range want {
		if statuses[index] != want[index] {
			t.Fatalf("statuses = %v, want %v", statuses, want)
		}
	}

	down := env.waitEvent(t)
	if down.Kind != EventDown || down.Heartbeat.Message != "connection refused" {
		t.Fatalf("first event = %+v", down)
	}
	up := env.waitEvent(t)
	if up.Kind != EventUp || !up.DownSince.Equal(down.DownSince) {
		t.Fatalf("second event = %+v (down since %v)", up, down.DownSince)
	}
	if !downSince.IsZero() {
		t.Fatalf("downSince = %v after recovery, want zero", downSince)
	}

	stored, err := env.db.RecentHeartbeats(ctx, monitor.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 4 || stored[1].FailCount != 2 || stored[3].FailCount != 0 {
		t.Fatalf("stored heartbeats = %+v", stored)
	}
	if stored[3].LatencyMs == nil || *stored[3].LatencyMs != 12 || stored[0].LatencyMs != nil {
		t.Fatalf("latency: up=%v down=%v, want 12 and nil", stored[3].LatencyMs, stored[0].LatencyMs)
	}
	if len(env.sched.Recent(time.Time{})[monitor.ID]) != 4 {
		t.Fatal("in-memory history does not match the database")
	}
}

func TestRestartContinuesOutage(t *testing.T) {
	env := newHarness(t, pass)
	monitor := env.monitor(t, true)

	now := time.Now().UTC().Truncate(time.Second)
	for index, status := range []db.Status{db.StatusUp, db.StatusPending, db.StatusDown, db.StatusDown} {
		heartbeat := db.Heartbeat{MonitorID: monitor.ID, Time: now.Add(time.Duration(index-4) * time.Minute), Status: status, FailCount: index}
		if err := env.db.InsertHeartbeat(context.Background(), heartbeat); err != nil {
			t.Fatal(err)
		}
	}

	if err := env.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	event := env.waitEvent(t)
	if event.Kind != EventUp || !event.DownSince.Equal(now.Add(-2*time.Minute)) {
		t.Fatalf("event = %v down since %v, want up with down since %v", event.Kind, event.DownSince, now.Add(-2*time.Minute))
	}
	if beats := env.waitBeats(t, monitor.ID, 5); beats[0].Status != db.StatusUp {
		t.Fatal("history was not loaded from the database")
	}
}

func TestRestartKeepsRetryCount(t *testing.T) {
	env := newHarness(t, miss)
	monitor := env.monitor(t, true)
	heartbeat := db.Heartbeat{MonitorID: monitor.ID, Time: time.Now().Add(-time.Minute), Status: db.StatusPending, FailCount: 1}
	if err := env.db.InsertHeartbeat(context.Background(), heartbeat); err != nil {
		t.Fatal(err)
	}

	if err := env.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if event := env.waitEvent(t); event.Kind != EventDown {
		t.Fatalf("event = %v, want down on the first failure after restart", event.Kind)
	}
}

func TestSetPauseAndRemove(t *testing.T) {
	env := newHarness(t, pass)
	if err := env.sched.Set(db.Monitor{}); err == nil {
		t.Fatal("Set before Start: want error")
	}
	if err := env.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	monitor := env.monitor(t, true)
	if err := env.sched.Set(monitor); err != nil {
		t.Fatal(err)
	}
	env.waitBeats(t, monitor.ID, 1)

	monitor.Active = false
	if err := env.sched.Set(monitor); err != nil {
		t.Fatal(err)
	}
	if len(env.sched.running) != 0 {
		t.Fatal("paused monitor still has a runner")
	}
	if len(env.sched.Recent(time.Time{})[monitor.ID]) != 1 {
		t.Fatal("pause dropped the heartbeat history")
	}

	env.sched.Remove(monitor.ID)
	if len(env.sched.Recent(time.Time{})) != 0 {
		t.Fatal("Remove kept the heartbeat history")
	}
}

func TestStartSkipsPausedMonitors(t *testing.T) {
	env := newHarness(t, pass)
	active := env.monitor(t, true)
	env.monitor(t, false)
	if err := env.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(env.sched.running) != 1 || env.sched.running[active.ID] == nil {
		t.Fatalf("runners = %v, want only monitor %d", env.sched.running, active.ID)
	}
	if err := env.sched.Start(context.Background()); err == nil {
		t.Fatal("second Start: want error")
	}
}

func TestRecentSince(t *testing.T) {
	env := newHarness(t)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for index := range 3 {
		env.sched.remember(context.Background(), db.Heartbeat{MonitorID: 1, Time: start.Add(time.Duration(index) * time.Minute)})
	}
	if got := env.sched.Recent(start.Add(time.Minute))[1]; len(got) != 1 || !got[0].Time.Equal(start.Add(2*time.Minute)) {
		t.Fatalf("Recent(since) = %+v, want only the newest beat", got)
	}
	if got := env.sched.Recent(start.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("Recent(future) = %+v, want empty", got)
	}
	if got := env.sched.Latest()[1]; !got.Time.Equal(start.Add(2 * time.Minute)) {
		t.Fatalf("Latest = %+v, want the newest beat", got)
	}
}

func TestHistoryIsCapped(t *testing.T) {
	env := newHarness(t)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for index := range historySize + 5 {
		env.sched.remember(context.Background(), db.Heartbeat{MonitorID: 1, Time: start.Add(time.Duration(index) * time.Second)})
	}
	beats := env.sched.Recent(time.Time{})[1]
	if len(beats) != historySize || !beats[0].Time.Equal(start.Add(5*time.Second)) {
		t.Fatalf("len = %d, first = %v; want the newest %d", len(beats), beats[0].Time, historySize)
	}
}

func TestTimeoutMessage(t *testing.T) {
	env := newHarness(t)
	monitor := db.Monitor{Type: db.TypeTCP, Timeout: 50 * time.Millisecond}
	if res := env.sched.runChecker(context.Background(), monitor); res.OK || res.Message != "timed out after 50ms" {
		t.Fatalf("got %+v", res)
	}
	monitor.Type = "smtp"
	if res := env.sched.runChecker(context.Background(), monitor); res.OK || res.Message != `unknown monitor type "smtp"` {
		t.Fatalf("got %+v", res)
	}
}

func TestStopDuringCheckRecordsNothing(t *testing.T) {
	env := newHarness(t)
	if err := env.sched.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	monitor, err := env.db.CreateMonitor(context.Background(), db.Monitor{
		Name: "slow", Type: db.TypeTCP, Target: "x:1",
		Interval: time.Minute, Timeout: 30 * time.Second, Active: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.sched.Set(monitor); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	done := make(chan struct{})
	go func() { env.sched.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not interrupt a running check")
	}
	if beats, _ := env.db.RecentHeartbeats(context.Background(), monitor.ID, 10); len(beats) != 0 {
		t.Fatalf("a cancelled check was stored: %+v", beats)
	}
}

func TestRemovedMonitorStaysRemoved(t *testing.T) {
	env := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	env.sched.remember(ctx, db.Heartbeat{MonitorID: 7})
	if len(env.sched.Recent(time.Time{})) != 0 {
		t.Fatal("a stopped monitor added a heartbeat to the history")
	}
}
