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
	Previous  *db.Status   // status before this check; nil for a new monitor
	DownSince time.Time    // start of the outage (the first DOWN heartbeat)
}

// Options configures a Scheduler.
type Options struct {
	Logger    *slog.Logger
	UserAgent string // sent by HTTP checks, e.g. "we-up/v1.0.0"
	// OnEvent is called for every status change, from the monitor's own
	// goroutine. It must return quickly (queue the work, do not send).
	OnEvent func(Event)
	// Checkers replaces the built-in checkers. Tests use it.
	Checkers map[string]Checker
}

// Scheduler runs one goroutine per active monitor.
type Scheduler struct {
	db          *db.DB
	log         *slog.Logger
	checkers    map[string]Checker
	onEvent     func(Event)
	startJitter time.Duration // spreads first checks so they do not all run at once

	// ctlMu serializes Start, Set, Remove, and Stop. It guards ctx and runners.
	ctlMu   sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	runners map[int64]*runner

	// histMu guards history. Monitor goroutines write it after every check.
	histMu  sync.RWMutex
	history map[int64][]db.Heartbeat
}

type runner struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// New returns a Scheduler. Call Start to begin checking.
func New(database *db.DB, opts Options) *Scheduler {
	s := &Scheduler{
		db:          database,
		log:         opts.Logger,
		checkers:    opts.Checkers,
		onEvent:     opts.OnEvent,
		startJitter: time.Second,
		runners:     make(map[int64]*runner),
		history:     make(map[int64][]db.Heartbeat),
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

// Start loads every active monitor and starts checking it. Checks stop when
// ctx is cancelled or Stop is called.
func (s *Scheduler) Start(ctx context.Context) error {
	monitors, err := s.db.ListActiveMonitors(ctx)
	if err != nil {
		return err
	}

	s.ctlMu.Lock()
	defer s.ctlMu.Unlock()
	if s.ctx != nil {
		return errors.New("scheduler already started")
	}
	s.ctx, s.cancel = context.WithCancel(ctx)

	for _, m := range monitors {
		if err := s.startLocked(m); err != nil {
			return err
		}
	}
	s.log.Info("scheduler started", "monitors", len(monitors))
	return nil
}

// Set starts, restarts, or stops checks for m after it is created or changed.
// A paused monitor (Active = false) stops but keeps its recent heartbeats.
func (s *Scheduler) Set(m db.Monitor) error {
	s.ctlMu.Lock()
	defer s.ctlMu.Unlock()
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
	s.ctlMu.Lock()
	defer s.ctlMu.Unlock()
	s.stopLocked(id)

	s.histMu.Lock()
	delete(s.history, id)
	s.histMu.Unlock()
}

// Stop stops all checks and waits for running checks to finish.
func (s *Scheduler) Stop() {
	s.ctlMu.Lock()
	defer s.ctlMu.Unlock()
	for id := range s.runners {
		s.stopLocked(id)
	}
	if s.cancel != nil {
		s.cancel()
	}
}

// Recent returns, for each monitor, its in-memory heartbeats newer than
// since (oldest first). Pass the zero time to get all of them.
func (s *Scheduler) Recent(since time.Time) map[int64][]db.Heartbeat {
	s.histMu.RLock()
	defer s.histMu.RUnlock()

	out := make(map[int64][]db.Heartbeat, len(s.history))
	for id, beats := range s.history {
		var newer []db.Heartbeat
		for _, hb := range beats {
			if hb.Time.After(since) {
				newer = append(newer, hb)
			}
		}
		if len(newer) > 0 {
			out[id] = newer
		}
	}
	return out
}

// startLocked restores m's state from the database and starts its
// goroutine. The caller holds ctlMu.
func (s *Scheduler) startLocked(m db.Monitor) error {
	recent, err := s.db.RecentHeartbeats(s.ctx, m.ID, historySize)
	if err != nil {
		return fmt.Errorf("monitor %d: %w", m.ID, err)
	}

	// Continue where the last run stopped, so a restart neither resets the
	// retry count nor hides an outage that is still going on.
	var st state
	var downSince time.Time
	if len(recent) > 0 {
		last := recent[len(recent)-1]
		st = state{status: last.Status, failCount: last.FailCount, known: true}
		if last.Status == db.StatusDown {
			since, err := s.db.DownSince(s.ctx, m.ID)
			if err != nil {
				return fmt.Errorf("monitor %d: %w", m.ID, err)
			}
			downSince = last.Time
			if since != nil {
				downSince = *since
			}
		}
	}

	s.histMu.Lock()
	s.history[m.ID] = recent
	s.histMu.Unlock()

	ctx, cancel := context.WithCancel(s.ctx)
	r := &runner{cancel: cancel, done: make(chan struct{})}
	s.runners[m.ID] = r
	go func() {
		defer close(r.done)
		s.run(ctx, m, st, downSince)
	}()
	return nil
}

// stopLocked stops m's goroutine and waits for it. The caller holds ctlMu.
func (s *Scheduler) stopLocked(id int64) {
	r, ok := s.runners[id]
	if !ok {
		return
	}
	r.cancel()
	<-r.done
	delete(s.runners, id)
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
// change. It returns the new state and outage start time.
func (s *Scheduler) checkOnce(ctx context.Context, m *db.Monitor, st state, downSince time.Time) (state, time.Time) {
	res := s.runChecker(ctx, *m)
	if ctx.Err() != nil {
		return st, downSince // stopping: the result is not real
	}

	newSt, kind := next(st, res.OK, m.Retries)
	hb := db.Heartbeat{
		MonitorID: m.ID,
		Time:      time.Now().UTC().Truncate(time.Second),
		Status:    newSt.status,
		FailCount: newSt.failCount,
		LatencyMs: latencyMs(res),
		Message:   res.Message,
	}

	if err := s.db.InsertHeartbeat(ctx, hb); err != nil {
		s.log.Error("save heartbeat", "monitor", m.Name, "err", err)
	}
	s.remember(hb)
	s.saveCertExpiry(ctx, m, res.CertExpiresAt)

	switch kind {
	case EventDown:
		downSince = hb.Time
		s.log.Warn("monitor down", "monitor", m.Name, "message", hb.Message)
	case EventUp:
		s.log.Info("monitor up", "monitor", m.Name, "down_for", hb.Time.Sub(downSince))
	}
	if kind != noEvent {
		e := Event{Kind: kind, Monitor: *m, Heartbeat: hb, DownSince: downSince}
		if st.known {
			e.Previous = &st.status
		}
		s.onEvent(e)
	}
	if kind == EventUp {
		downSince = time.Time{}
	}
	return newSt, downSince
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
func (s *Scheduler) remember(hb db.Heartbeat) {
	s.histMu.Lock()
	defer s.histMu.Unlock()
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

// latencyMs converts a check's latency to whole milliseconds (rounded).
// It returns nil when the check got no answer.
func latencyMs(res Result) *int64 {
	if res.Latency <= 0 {
		return nil
	}
	ms := res.Latency.Round(time.Millisecond).Milliseconds()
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
