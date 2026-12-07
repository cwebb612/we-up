package check

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

const historySize = 100

type Event struct {
	Kind      EventKind
	Monitor   db.Monitor
	Heartbeat db.Heartbeat
	DownSince time.Time
}

type Options struct {
	Logger        *slog.Logger
	UserAgent     string
	RetentionDays int
	// OnEvent runs on the monitor's own goroutine: it must only queue work.
	OnEvent  func(Event)
	Checkers map[string]Checker
}

type Scheduler struct {
	db            *db.DB
	log           *slog.Logger
	checkers      map[string]Checker
	onEvent       func(Event)
	retentionDays int
	startJitter   time.Duration
	goroutines    sync.WaitGroup

	// mutex guards the fields below.
	mutex   sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	running map[int64]context.CancelFunc
	history map[int64][]db.Heartbeat
}

func New(database *db.DB, options Options) *Scheduler {
	scheduler := &Scheduler{
		db:            database,
		log:           options.Logger,
		checkers:      options.Checkers,
		onEvent:       options.OnEvent,
		retentionDays: options.RetentionDays,
		startJitter:   time.Second,
		running:       make(map[int64]context.CancelFunc),
		history:       make(map[int64][]db.Heartbeat),
	}
	if scheduler.log == nil {
		scheduler.log = slog.Default()
	}
	if scheduler.checkers == nil {
		scheduler.checkers = defaultCheckers(options.UserAgent)
	}
	if scheduler.onEvent == nil {
		scheduler.onEvent = func(Event) {}
	}
	return scheduler
}

func (scheduler *Scheduler) Start(ctx context.Context) error {
	monitors, err := scheduler.db.ListActiveMonitors(ctx)
	if err != nil {
		return err
	}

	scheduler.mutex.Lock()
	defer scheduler.mutex.Unlock()
	if scheduler.ctx != nil {
		return errors.New("scheduler already started")
	}
	scheduler.ctx, scheduler.cancel = context.WithCancel(ctx)

	for _, monitor := range monitors {
		if err := scheduler.startLocked(monitor); err != nil {
			return err
		}
	}
	if scheduler.retentionDays > 0 {
		ctx := scheduler.ctx
		scheduler.goroutines.Go(func() { scheduler.db.RunRetention(ctx, scheduler.retentionDays, scheduler.log) })
	}
	scheduler.log.Info("scheduler started", "monitors", len(monitors))
	return nil
}

func (scheduler *Scheduler) Set(monitor db.Monitor) error {
	scheduler.mutex.Lock()
	defer scheduler.mutex.Unlock()
	if scheduler.ctx == nil {
		return errors.New("scheduler not started")
	}
	scheduler.stopLocked(monitor.ID)
	if !monitor.Active {
		return nil
	}
	return scheduler.startLocked(monitor)
}

func (scheduler *Scheduler) Remove(id int64) {
	scheduler.mutex.Lock()
	defer scheduler.mutex.Unlock()
	scheduler.stopLocked(id)
	delete(scheduler.history, id)
}

func (scheduler *Scheduler) Stop() {
	scheduler.mutex.Lock()
	if scheduler.cancel != nil {
		scheduler.cancel()
	}
	clear(scheduler.running)
	scheduler.mutex.Unlock()
	scheduler.goroutines.Wait()
}

func (scheduler *Scheduler) Recent(since time.Time) map[int64][]db.Heartbeat {
	scheduler.mutex.Lock()
	defer scheduler.mutex.Unlock()

	out := make(map[int64][]db.Heartbeat, len(scheduler.history))
	for id, beats := range scheduler.history {
		for _, heartbeat := range beats {
			if heartbeat.Time.After(since) {
				out[id] = append(out[id], heartbeat)
			}
		}
	}
	return out
}

func (scheduler *Scheduler) Latest() map[int64]db.Heartbeat {
	scheduler.mutex.Lock()
	defer scheduler.mutex.Unlock()

	out := make(map[int64]db.Heartbeat, len(scheduler.history))
	for id, beats := range scheduler.history {
		if len(beats) > 0 {
			out[id] = beats[len(beats)-1]
		}
	}
	return out
}

func (scheduler *Scheduler) startLocked(monitor db.Monitor) error {
	recent, err := scheduler.db.RecentHeartbeats(scheduler.ctx, monitor.ID, historySize)
	if err != nil {
		return fmt.Errorf("monitor %d: %w", monitor.ID, err)
	}

	current := initialState
	var downSince time.Time
	if len(recent) > 0 {
		last := recent[len(recent)-1]
		current = state{status: last.Status, failCount: last.FailCount}
		if last.Status == db.StatusDown {
			if downSince, err = scheduler.db.DownSince(scheduler.ctx, monitor.ID); err != nil {
				return fmt.Errorf("monitor %d: %w", monitor.ID, err)
			}
		}
	}
	scheduler.history[monitor.ID] = recent

	ctx, cancel := context.WithCancel(scheduler.ctx)
	scheduler.running[monitor.ID] = cancel
	scheduler.goroutines.Go(func() { scheduler.run(ctx, monitor, current, downSince) })
	return nil
}

// stopLocked does not wait: a check that is still running sees its context
// end and records nothing.
func (scheduler *Scheduler) stopLocked(id int64) {
	if cancel, ok := scheduler.running[id]; ok {
		cancel()
		delete(scheduler.running, id)
	}
}

func (scheduler *Scheduler) run(ctx context.Context, monitor db.Monitor, current state, downSince time.Time) {
	if scheduler.startJitter > 0 && !sleep(ctx, rand.N(scheduler.startJitter)) {
		return
	}
	for {
		current, downSince = scheduler.checkOnce(ctx, &monitor, current, downSince)
		if !sleep(ctx, monitor.Interval) {
			return
		}
	}
}

func (scheduler *Scheduler) checkOnce(ctx context.Context, monitor *db.Monitor, current state, downSince time.Time) (state, time.Time) {
	result := scheduler.runChecker(ctx, *monitor)
	monitorWasStopped := ctx.Err() != nil
	if monitorWasStopped {
		return current, downSince
	}

	current, event := next(current, result.OK, monitor.Retries)
	heartbeat := db.Heartbeat{
		MonitorID: monitor.ID,
		Time:      time.Now().UTC().Truncate(time.Second),
		Status:    current.status,
		FailCount: current.failCount,
		LatencyMs: latencyMs(result.Latency),
		Message:   result.Message,
	}
	if err := scheduler.db.InsertHeartbeat(ctx, heartbeat); err != nil {
		scheduler.log.Error("save heartbeat", "monitor", monitor.Name, "err", err)
	}
	scheduler.remember(ctx, heartbeat)
	scheduler.checkCert(ctx, monitor, result.CertExpiresAt, heartbeat)

	switch event {
	case EventDown:
		downSince = heartbeat.Time
		scheduler.log.Warn("monitor down", "monitor", monitor.Name, "message", heartbeat.Message)
		scheduler.onEvent(Event{Kind: event, Monitor: *monitor, Heartbeat: heartbeat, DownSince: downSince})
	case EventUp:
		scheduler.log.Info("monitor up", "monitor", monitor.Name, "down_for", heartbeat.Time.Sub(downSince))
		scheduler.onEvent(Event{Kind: event, Monitor: *monitor, Heartbeat: heartbeat, DownSince: downSince})
		downSince = time.Time{}
	}
	return current, downSince
}

func (scheduler *Scheduler) runChecker(ctx context.Context, monitor db.Monitor) Result {
	checker, ok := scheduler.checkers[monitor.Type]
	if !ok {
		return Result{Message: fmt.Sprintf("unknown monitor type %q", monitor.Type)}
	}

	checkCtx, cancel := context.WithTimeout(ctx, monitor.Timeout)
	defer cancel()
	result := checker.Check(checkCtx, monitor)
	if !result.OK && errors.Is(checkCtx.Err(), context.DeadlineExceeded) {
		result.Message = "timed out after " + monitor.Timeout.String()
	}
	return result
}

func (scheduler *Scheduler) remember(ctx context.Context, heartbeat db.Heartbeat) {
	scheduler.mutex.Lock()
	defer scheduler.mutex.Unlock()
	monitorWasRemoved := ctx.Err() != nil
	if monitorWasRemoved {
		return
	}
	beats := append(scheduler.history[heartbeat.MonitorID], heartbeat)
	if len(beats) > historySize {
		beats = beats[len(beats)-historySize:]
	}
	scheduler.history[heartbeat.MonitorID] = beats
}

func latencyMs(latency time.Duration) *int64 {
	if latency <= 0 {
		return nil
	}
	return new(latency.Round(time.Millisecond).Milliseconds())
}

func sleep(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
