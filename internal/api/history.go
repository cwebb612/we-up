package api

import (
	"context"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// heartbeatJSON is one check result.
type heartbeatJSON struct {
	Time      time.Time `json:"time"`
	Status    db.Status `json:"status"`
	LatencyMs *int64    `json:"latency_ms"`
	Message   string    `json:"message"`
}

func toHeartbeatsJSON(beats []db.Heartbeat) []heartbeatJSON {
	out := make([]heartbeatJSON, 0, len(beats))
	for _, hb := range beats {
		out = append(out, heartbeatJSON{Time: hb.Time, Status: hb.Status, LatencyMs: hb.LatencyMs, Message: hb.Message})
	}
	return out
}

// summary counts monitors by status.
func (s *server) summary(w http.ResponseWriter, r *http.Request) {
	monitors, err := s.db.ListMonitors(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	latest := s.checks.Latest()
	counts := map[string]int{"up": 0, "down": 0, "pending": 0, "paused": 0, "total": len(monitors)}
	for _, m := range monitors {
		hb, ok := latest[m.ID]
		counts[statusOf(m, hb, ok)]++
	}
	writeData(w, http.StatusOK, counts)
}

// recentHeartbeats returns the in-memory heartbeats of every monitor,
// keyed by monitor ID. With ?since=, only newer ones (for polling).
func (s *server) recentHeartbeats(w http.ResponseWriter, r *http.Request) {
	q, ok := readListQuery(w, r)
	if !ok {
		return
	}
	out := make(map[int64][]heartbeatJSON)
	for id, beats := range s.checks.Recent(q.since) {
		out[id] = toHeartbeatsJSON(beats)
	}
	writeData(w, http.StatusOK, out)
}

// monitorHeartbeats returns stored heartbeats of one monitor, oldest first:
// the newest ?limit= between ?since= and ?until=.
func (s *server) monitorHeartbeats(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMonitor(w, r)
	if !ok {
		return
	}
	q, ok := readListQuery(w, r)
	if !ok {
		return
	}
	beats, err := s.db.Heartbeats(r.Context(), m.ID, q.since, q.until, q.limit)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, toHeartbeatsJSON(beats))
}

// statsWindows are the periods /stats reports on. JSON keys sort
// alphabetically, so they appear as 24h, 30d, 7d, 90d.
var statsWindows = []struct {
	name string
	d    time.Duration
}{
	{"24h", 24 * time.Hour},
	{"7d", 7 * 24 * time.Hour},
	{"30d", 30 * 24 * time.Hour},
	{"90d", 90 * 24 * time.Hour},
}

// monitorStats returns uptime and average latency for each window.
func (s *server) monitorStats(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMonitor(w, r)
	if !ok {
		return
	}
	uptime := make(map[string]*float64, len(statsWindows))
	latency := make(map[string]*int64, len(statsWindows))
	for _, win := range statsWindows {
		st, err := s.stats.get(r.Context(), m.ID, win.d)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		uptime[win.name] = st.Uptime()
		if st.AvgLatencyMs != nil {
			ms := int64(math.Round(*st.AvgLatencyMs))
			latency[win.name] = &ms
		} else {
			latency[win.name] = nil
		}
	}
	hb, hasLatest := s.checks.Latest()[m.ID]
	writeData(w, http.StatusOK, map[string]any{
		"monitor_id":      m.ID,
		"status":          statusOf(m, hb, hasLatest),
		"uptime":          uptime,
		"latency_ms":      latency,
		"cert_expires_at": m.CertExpiresAt,
	})
}

type outageJSON struct {
	Start     time.Time  `json:"start"`
	End       *time.Time `json:"end"` // null while the outage goes on
	DurationS int64      `json:"duration_s"`
	Message   string     `json:"message"`
}

// monitorOutages returns DOWN periods, newest first.
func (s *server) monitorOutages(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMonitor(w, r)
	if !ok {
		return
	}
	q, ok := readListQuery(w, r)
	if !ok {
		return
	}
	outages, err := s.db.Outages(r.Context(), m.ID, q.since, q.limit)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := make([]outageJSON, 0, len(outages))
	for _, o := range outages {
		end := time.Now()
		if o.End != nil {
			end = *o.End
		}
		out = append(out, outageJSON{Start: o.Start, End: o.End, DurationS: int64(end.Sub(o.Start) / time.Second), Message: o.Message})
	}
	writeData(w, http.StatusOK, out)
}

// statsCache keeps each (monitor, window) result for a minute. The
// dashboard polls every 10 s; this makes SQLite count heartbeats at most
// once a minute (PLAN.md section 3, "Data retention").
type statsCache struct {
	db      *db.DB
	mu      sync.Mutex
	entries map[statsKey]statsEntry
}

const statsCacheTTL = time.Minute

type statsKey struct {
	monitorID int64
	window    time.Duration
}

type statsEntry struct {
	stats   db.Stats
	expires time.Time
}

func newStatsCache(d *db.DB) *statsCache {
	return &statsCache{db: d, entries: make(map[statsKey]statsEntry)}
}

func (c *statsCache) get(ctx context.Context, monitorID int64, window time.Duration) (db.Stats, error) {
	key := statsKey{monitorID, window}
	now := time.Now()

	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && now.Before(e.expires) {
		return e.stats, nil
	}

	st, err := c.db.MonitorStats(ctx, monitorID, now.Add(-window))
	if err != nil {
		return db.Stats{}, err
	}
	// An empty result is cheap to count again, and caching it would hide a
	// new monitor's first heartbeats for a minute.
	if st.Up+st.Down > 0 {
		c.mu.Lock()
		c.entries[key] = statsEntry{stats: st, expires: now.Add(statsCacheTTL)}
		c.mu.Unlock()
	}
	return st, nil
}

// forget drops a deleted monitor's entries.
func (c *statsCache) forget(monitorID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		if key.monitorID == monitorID {
			delete(c.entries, key)
		}
	}
}
