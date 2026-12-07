package api

import (
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

type heartbeatJSON struct {
	Time      time.Time `json:"time"`
	Status    db.Status `json:"status"`
	LatencyMs *int64    `json:"latency_ms"`
	Message   string    `json:"message"`
}

func toHeartbeatJSON(heartbeat db.Heartbeat) heartbeatJSON {
	return heartbeatJSON{Time: heartbeat.Time, Status: heartbeat.Status, LatencyMs: heartbeat.LatencyMs, Message: heartbeat.Message}
}

func (api *server) summary(writer http.ResponseWriter, request *http.Request) {
	monitors, err := api.db.ListMonitors(request.Context())
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	latest := api.checks.Latest()
	counts := map[string]int{"up": 0, "down": 0, "pending": 0, "paused": 0, "total": len(monitors)}
	for _, monitor := range monitors {
		counts[statusOf(monitor, latestOf(latest, monitor.ID))]++
	}
	writeData(writer, http.StatusOK, counts)
}

func (api *server) recentHeartbeats(writer http.ResponseWriter, request *http.Request) {
	query, ok := readListQuery(writer, request)
	if !ok {
		return
	}
	out := make(map[int64][]heartbeatJSON)
	for id, beats := range api.checks.Recent(query.since) {
		out[id] = mapSlice(beats, toHeartbeatJSON)
	}
	writeData(writer, http.StatusOK, out)
}

func (api *server) monitorHeartbeats(writer http.ResponseWriter, request *http.Request) {
	monitor, ok := api.loadMonitor(writer, request)
	if !ok {
		return
	}
	query, ok := readListQuery(writer, request)
	if !ok {
		return
	}
	beats, err := api.db.Heartbeats(request.Context(), monitor.ID, query.since, query.until, query.limit)
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	writeData(writer, http.StatusOK, mapSlice(beats, toHeartbeatJSON))
}

type statsWindow struct {
	name     string
	duration time.Duration
}

var statsWindows = []statsWindow{
	{"24h", 24 * time.Hour},
	{"7d", 7 * 24 * time.Hour},
	{"30d", 30 * 24 * time.Hour},
	{"90d", 90 * 24 * time.Hour},
}

func (api *server) monitorStats(writer http.ResponseWriter, request *http.Request) {
	monitor, ok := api.loadMonitor(writer, request)
	if !ok {
		return
	}
	uptime := make(map[string]*float64, len(statsWindows))
	latency := make(map[string]*int64, len(statsWindows))
	for _, period := range statsWindows {
		stats, err := api.stats.get(request.Context(), monitor.ID, period.duration)
		if err != nil {
			api.serverError(writer, request, err)
			return
		}
		uptime[period.name] = stats.Uptime()
		latency[period.name] = nil
		if stats.AvgLatencyMs != nil {
			latency[period.name] = new(roundMs(*stats.AvgLatencyMs))
		}
	}
	writeData(writer, http.StatusOK, map[string]any{
		"monitor_id":      monitor.ID,
		"status":          statusOf(monitor, latestOf(api.checks.Latest(), monitor.ID)),
		"uptime":          uptime,
		"latency_ms":      latency,
		"cert_expires_at": monitor.CertExpiresAt,
	})
}

const latencyPoints = 144

type latencyPointJSON struct {
	Time      time.Time `json:"time"`
	LatencyMs int64     `json:"latency_ms"`
}

func (api *server) monitorLatency(writer http.ResponseWriter, request *http.Request) {
	monitor, ok := api.loadMonitor(writer, request)
	if !ok {
		return
	}
	window := 24 * time.Hour
	if value := request.URL.Query().Get("window"); value != "" {
		index := slices.IndexFunc(statsWindows, func(period statsWindow) bool { return period.name == value })
		if index < 0 {
			writeError(writer, http.StatusBadRequest, `window: must be "24h", "7d", "30d", or "90d"`)
			return
		}
		window = statsWindows[index].duration
	}
	points, err := api.db.Latency(request.Context(), monitor.ID, time.Now().Add(-window), window/latencyPoints)
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	writeData(writer, http.StatusOK, mapSlice(points, func(point db.LatencyPoint) latencyPointJSON {
		return latencyPointJSON{Time: point.Time, LatencyMs: roundMs(point.AvgLatencyMs)}
	}))
}

func roundMs(milliseconds float64) int64 {
	return int64(math.Round(milliseconds))
}

type outageJSON struct {
	Start     time.Time  `json:"start"`
	End       *time.Time `json:"end"`
	DurationS int64      `json:"duration_s"`
	Message   string     `json:"message"`
}

func (api *server) monitorOutages(writer http.ResponseWriter, request *http.Request) {
	monitor, ok := api.loadMonitor(writer, request)
	if !ok {
		return
	}
	query, ok := readListQuery(writer, request)
	if !ok {
		return
	}
	outages, err := api.db.Outages(request.Context(), monitor.ID, query.since, query.limit)
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	now := time.Now()
	writeData(writer, http.StatusOK, mapSlice(outages, func(outage db.Outage) outageJSON {
		return outageJSON{Start: outage.Start, End: outage.End, DurationS: int64(outage.Duration(now) / time.Second), Message: outage.Message}
	}))
}
