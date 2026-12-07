package api

import (
	"math"
	"net/http"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// heartbeatJSON is one check result.
type heartbeatJSON struct {
	Time      time.Time `json:"time"`
	Status    db.Status `json:"status"` // "up", "down", or "pending"
	LatencyMs *int64    `json:"latency_ms"`
	Message   string    `json:"message"`
}

func toHeartbeatJSON(hb db.Heartbeat) heartbeatJSON {
	return heartbeatJSON{Time: hb.Time, Status: hb.Status, LatencyMs: hb.LatencyMs, Message: hb.Message}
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
		counts[statusOf(m, latestOf(latest, m.ID))]++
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
		out[id] = mapSlice(beats, toHeartbeatJSON)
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
	writeData(w, http.StatusOK, mapSlice(beats, toHeartbeatJSON))
}

// statsWindows are the periods /stats reports on.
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
		latency[win.name] = nil
		if st.AvgLatencyMs != nil {
			ms := int64(math.Round(*st.AvgLatencyMs))
			latency[win.name] = &ms
		}
	}
	writeData(w, http.StatusOK, map[string]any{
		"monitor_id":      m.ID,
		"status":          statusOf(m, latestOf(s.checks.Latest(), m.ID)),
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
	now := time.Now()
	writeData(w, http.StatusOK, mapSlice(outages, func(o db.Outage) outageJSON {
		return outageJSON{Start: o.Start, End: o.End, DurationS: int64(o.Duration(now) / time.Second), Message: o.Message}
	}))
}
