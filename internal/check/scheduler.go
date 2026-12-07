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

// historySize is how many recent heartbeats per monitor stay in memory for
// the dashboard's heartbeat bars.
const historySize = 100

// Event is a status change that should send an alert.
type Event struct {
	Kind      EventKind
	Monitor   db.Monitor
	Heartbeat db.Heartbeat // the check that caused the change
	DownSince time.Time    // start of the outage (its first DOWN heartbeat)
}

// Options configures a Scheduler.
type Options struct {
	Logger        *slog.Logger
	UserAgent     string // sent by HTTP checks, e.g. "we-up/v1.0.0"
	RetentionDays int    // delete heartbeats older than this; 0 disables cleanup
	// OnEvent is called for every status change, from the monitor's own
	// goroutine. It must return quickly (queue the work, do not send).
	OnEvent func(Event)
	// Checkers replaces the built-in checkers. Tests use it.
	Checkers map[string]Checker
}

// Scheduler runs one goroutine per active monitor, plus the daily
// heartbeat cleanup.
type Scheduler struct {
	db            *db.DB
	log           *slog.Logger
	checkers      map[string]Checker
	onEvent       func(Event)
	retentionDays int
	startJitter   time.Duration // spreads first checks so they do not all run at once

	wg sync.WaitGroup // every goroutine the scheduler started

	mu      sync.Mutex // guards the fields below
	ctx     context.Context
	cancel  context.CancelFunc
	running map[int64]context.CancelFunc // stops a monitor's goroutine
	history map[int64][]db.Heartbeat     // newest last
}

// New returns a Scheduler. Call Start to begin checking.
func New(database *db.DB, opts Options) *Scheduler {
	s := &Scheduler{
		db:            database,
		log:           opts.Logger,
		checkers:      opts.Checkers,
		onEvent:       opts.OnEvent,
		retentionDays: opts.RetentionDays,
		startJitter:   time.Second,
		running:       make(map[int64]context.CancelFunc),
		history:       make(map[int64][]db.Heartbeat),
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.checkers == nil {
		s.checkers = defaultCheckers(opts.UserAgent)
	}
	if s.onEvent == nil {
		s.onEvent = func(Event) {}
	}
	return s
}

// Start loads every active monitor and starts checking it. Everything stops
// when ctx is cancelled or Stop is called.
func (s *Scheduler) Start(ctx context.Context) error {
	monitors, err := s.db.ListActiveMonitors(ctx)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx != nil {
		return errors.New("scheduler already started")
	}
	s.ctx, s.cancel = context.WithCancel(ctx)

	for _, m := range monitors {
		if err := s.startLocked(m); err != nil {
			return err
		}
	}
	if s.retentionDays > 0 {
		ctx := s.ctx
		s.wg.Go(func() { s.db.RunRetention(ctx, s.retentionDays, s.log) })
	}
	s.log.Info("scheduler started", "monitors", len(monitors))
	return nil
}

// Set starts, restarts, or stops checks for m after it is created or changed.
// A paused monitor (Active = false) stops but keeps its recent heartbeats.
func (s *Scheduler) Set(m db.Monitor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil {
		return errors.New("scheduler not started")
	}
	s.stopLocked(m.ID)
	if !m.Active {
		return nil
	}
	return s.startLocked(m)
}

// Remove stops checks for a deleted monitor and forgets its heartbeats.
func (s *Scheduler) Remove(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked(id)
	delete(s.history, id)
}

// Stop stops everything and waits until running checks have finished, so
// the database can be closed safely afterwards.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	clear(s.running)
	s.mu.Unlock()
	s.wg.Wait()
}

// Recent returns, for each monitor, its in-memory heartbeats newer than
// since (oldest first). Pass the zero time to get all of them.
func (s *Scheduler) Recent(since time.Time) map[int64][]db.Heartbeat {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make(map[int64][]db.Heartbeat, len(s.history))
	for id, beats := range s.history {
		for _, hb := range beats {
			if hb.Time.After(since) {
				out[id] = append(out[id], hb)
			}
		}
	}
	return out
}

// Latest returns the newest in-memory heartbeat of each monitor.
func (s *Scheduler) Latest() map[int64]db.Heartbeat {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make(map[int64]db.Heartbeat, len(s.history))
	for id, beats := range s.history {
		if len(beats) > 0 {
			out[id] = beats[len(beats)-1]
		}
	}
	return out
}

// startLocked restores m's state from the database and starts its
// goroutine. The caller holds mu.
func (s *Scheduler) startLocked(m db.Monitor) error {
	recent, err := s.db.RecentHeartbeats(s.ctx, m.ID, historySize)
	if err != nil {
		return fmt.Errorf("monitor %d: %w", m.ID, err)
	}

	// Continue where the last run stopped, so a restart neither resets the
	// retry count nor hides an outage that is still going on.
	st := initialState
	var downSince time.Time
	if len(recent) > 0 {
		last := recent[len(recent)-1]
		st = state{status: last.Status, failCount: last.FailCount}
		if last.Status == db.StatusDown {
			if downSince, err = s.db.DownSince(s.ctx, m.ID); err != nil {
				return fmt.Errorf("monitor %d: %w", m.ID, err)
			}
		}
	}
	s.history[m.ID] = recent

	ctx, cancel := context.WithCancel(s.ctx)
	s.running[m.ID] = cancel
	s.wg.Go(func() { s.run(ctx, m, st, downSince) })
	return nil
}

// stopLocked stops m's goroutine. It does not wait: a check that is still
// running sees its context end and records nothing. The caller holds mu.
func (s *Scheduler) stopLocked(id int64) {
	if cancel, ok := s.running[id]; ok {
		cancel()
		delete(s.running, id)
	}
}

// run checks m until ctx ends. The next check starts one interval after the
// previous one finished, so checks of one monitor never overlap.
func (s *Scheduler) run(ctx context.Context, m db.Monitor, st state, downSince time.Time) {
	if s.startJitter > 0 && !sleep(ctx, rand.N(s.startJitter)) {
		return
	}
	for {
		st, downSince = s.checkOnce(ctx, &m, st, downSince)
		if !sleep(ctx, m.Interval) {
			return
		}
	}
}

// checkOnce runs one check, stores the heartbeat, and reports a status
// change. It returns the new state and the outage start time.
func (s *Scheduler) checkOnce(ctx context.Context, m *db.Monitor, st state, downSince time.Time) (state, time.Time) {
	res := s.runChecker(ctx, *m)
	if ctx.Err() != nil {
		return st, downSince // the monitor was stopped: the result is not real
	}

	st, event := next(st, res.OK, m.Retries)
	hb := db.Heartbeat{
		MonitorID: m.ID,
		Time:      time.Now().UTC().Truncate(time.Second),
		Status:    st.status,
		FailCount: st.failCount,
		LatencyMs: latencyMs(res.Latency),
		Message:   res.Message,
	}
	if err := s.db.InsertHeartbeat(ctx, hb); err != nil {
		s.log.Error("save heartbeat", "monitor", m.Name, "err", err)
	}
	s.remember(ctx, hb)
	s.saveCertExpiry(ctx, m, res.CertExpiresAt)

	switch event {
	case EventDown:
		downSince = hb.Time
		s.log.Warn("monitor down", "monitor", m.Name, "message", hb.Message)
		s.onEvent(Event{Kind: event, Monitor: *m, Heartbeat: hb, DownSince: downSince})
	case EventUp:
		s.log.Info("monitor up", "monitor", m.Name, "down_for", hb.Time.Sub(downSince))
		s.onEvent(Event{Kind: event, Monitor: *m, Heartbeat: hb, DownSince: downSince})
		downSince = time.Time{}
	}
	return st, downSince
}

// runChecker runs the checker for m's type with m's timeout.
func (s *Scheduler) runChecker(ctx context.Context, m db.Monitor) Result {
	checker, ok := s.checkers[m.Type]
	if !ok {
		return Result{Message: fmt.Sprintf("unknown monitor type %q", m.Type)}
	}

	checkCtx, cancel := context.WithTimeout(ctx, m.Timeout)
	defer cancel()
	res := checker.Check(checkCtx, m)
	if !res.OK && errors.Is(checkCtx.Err(), context.DeadlineExceeded) {
		res.Message = "timed out after " + m.Timeout.String()
	}
	return res
}

// remember adds hb to the in-memory history, keeping the newest historySize.
// It does nothing if the monitor was stopped (ctx ended) in the meantime,
// so a removed monitor does not come back.
func (s *Scheduler) remember(ctx context.Context, hb db.Heartbeat) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	beats := append(s.history[hb.MonitorID], hb)
	if len(beats) > historySize {
		beats = beats[len(beats)-historySize:]
	}
	s.history[hb.MonitorID] = beats
}

// saveCertExpiry stores a new certificate expiry date when it changed.
func (s *Scheduler) saveCertExpiry(ctx context.Context, m *db.Monitor, expires *time.Time) {
	if expires == nil || (m.CertExpiresAt != nil && m.CertExpiresAt.Equal(*expires)) {
		return
	}
	if err := s.db.SetCertExpiry(ctx, m.ID, *expires); err != nil {
		s.log.Error("save certificate expiry", "monitor", m.Name, "err", err)
		return
	}
	m.CertExpiresAt = expires
}

// latencyMs rounds a latency to whole milliseconds. It returns nil when the
// check got no answer (latency 0).
func latencyMs(latency time.Duration) *int64 {
	if latency <= 0 {
		return nil
	}
	ms := latency.Round(time.Millisecond).Milliseconds()
	return &ms
}

// sleep waits for d or until ctx ends. It returns false if ctx ended.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
