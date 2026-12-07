package api

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cwebb612/we-up/internal/db"
)

type monitorJSON struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Type          string     `json:"type"`
	Target        string     `json:"target"`
	IntervalS     int64      `json:"interval_s"`
	TimeoutS      int64      `json:"timeout_s"`
	Retries       int        `json:"retries"`
	Keyword       string     `json:"keyword"`
	IgnoreTLS     bool       `json:"ignore_tls"`
	Active        bool       `json:"active"`
	CertExpiresAt *time.Time `json:"cert_expires_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`

	Status      string     `json:"status"`
	LastCheckAt *time.Time `json:"last_check_at"`
	LatencyMs   *int64     `json:"latency_ms"`
	Message     string     `json:"message"`
	Uptime24h   *float64   `json:"uptime_24h"`
}

func (api *server) toMonitorJSON(ctx context.Context, monitor db.Monitor, latest map[int64]db.Heartbeat) (monitorJSON, error) {
	stats, err := api.stats.get(ctx, monitor.ID, 24*time.Hour)
	if err != nil {
		return monitorJSON{}, err
	}
	heartbeat := latestOf(latest, monitor.ID)
	out := monitorJSON{
		ID: monitor.ID, Name: monitor.Name, Type: monitor.Type, Target: monitor.Target,
		IntervalS: int64(monitor.Interval / time.Second), TimeoutS: int64(monitor.Timeout / time.Second),
		Retries: monitor.Retries, Keyword: monitor.Keyword, IgnoreTLS: monitor.IgnoreTLS, Active: monitor.Active,
		CertExpiresAt: monitor.CertExpiresAt, CreatedAt: monitor.CreatedAt, UpdatedAt: monitor.UpdatedAt,
		Status:    statusOf(monitor, heartbeat),
		Uptime24h: stats.Uptime(),
	}
	if heartbeat != nil {
		out.LastCheckAt, out.LatencyMs, out.Message = &heartbeat.Time, heartbeat.LatencyMs, heartbeat.Message
	}
	return out, nil
}

func latestOf(latest map[int64]db.Heartbeat, monitorID int64) *db.Heartbeat {
	if heartbeat, ok := latest[monitorID]; ok {
		return &heartbeat
	}
	return nil
}

func statusOf(monitor db.Monitor, latest *db.Heartbeat) string {
	switch {
	case !monitor.Active:
		return "paused"
	case latest == nil:
		return db.StatusPending.String()
	default:
		return latest.Status.String()
	}
}

type monitorInput struct {
	Name      *string `json:"name"`
	Type      *string `json:"type"`
	Target    *string `json:"target"`
	IntervalS *int    `json:"interval_s"`
	TimeoutS  *int    `json:"timeout_s"`
	Retries   *int    `json:"retries"`
	Keyword   *string `json:"keyword"`
	IgnoreTLS *bool   `json:"ignore_tls"`
	Active    *bool   `json:"active"`
}

func (in monitorInput) applyTo(monitor *db.Monitor) {
	setTrimmed(&monitor.Name, in.Name)
	setTrimmed(&monitor.Type, in.Type)
	setTrimmed(&monitor.Target, in.Target)
	set(&monitor.Keyword, in.Keyword)
	set(&monitor.IgnoreTLS, in.IgnoreTLS)
	set(&monitor.Active, in.Active)
	set(&monitor.Retries, in.Retries)
	if in.IntervalS != nil {
		monitor.Interval = time.Duration(*in.IntervalS) * time.Second
	}
	if in.TimeoutS != nil {
		monitor.Timeout = time.Duration(*in.TimeoutS) * time.Second
	}
	if monitor.Type != db.TypeHTTP {
		monitor.Keyword, monitor.IgnoreTLS = "", false
	}
}

func set[T any](target, value *T) {
	if value != nil {
		*target = *value
	}
}

func setTrimmed(target, value *string) {
	if value != nil {
		*target = strings.TrimSpace(*value)
	}
}

func validName(name string) string {
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return "name: must be 1 to 100 characters"
	}
	return ""
}

func isHTTPURL(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func validateMonitor(monitor db.Monitor) string {
	if message := validName(monitor.Name); message != "" {
		return message
	}
	switch {
	case monitor.Type != db.TypeHTTP && monitor.Type != db.TypeTCP && monitor.Type != db.TypePing:
		return `type: must be "http", "tcp", or "ping"`
	case monitor.Interval < 10*time.Second || monitor.Interval > 24*time.Hour:
		return "interval_s: must be from 10 to 86400"
	case monitor.Timeout < time.Second || monitor.Timeout >= monitor.Interval:
		return "timeout_s: must be at least 1 and less than interval_s"
	case monitor.Retries < 0 || monitor.Retries > 10:
		return "retries: must be from 0 to 10"
	case monitor.Type == db.TypeHTTP && !isHTTPURL(monitor.Target):
		return "target: must be an http:// or https:// URL"
	case monitor.Type == db.TypeTCP && !isHostPort(monitor.Target):
		return "target: must be host:port, for example nas.lan:22"
	case monitor.Type == db.TypePing && !isHost(monitor.Target):
		return "target: must be a host name or IP address, for example nas.lan"
	}
	return ""
}

func isHostPort(address string) bool {
	host, port, err := net.SplitHostPort(address)
	portNumber, portErr := strconv.Atoi(port)
	return err == nil && host != "" && portErr == nil && portNumber >= 1 && portNumber <= 65535
}

func isHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	return host != "" && !strings.ContainsAny(host, ":/ \t")
}

func (api *server) listMonitors(writer http.ResponseWriter, request *http.Request) {
	monitors, err := api.db.ListMonitors(request.Context())
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	latest := api.checks.Latest()
	out := make([]monitorJSON, 0, len(monitors))
	for _, stored := range monitors {
		monitor, err := api.toMonitorJSON(request.Context(), stored, latest)
		if err != nil {
			api.serverError(writer, request, err)
			return
		}
		out = append(out, monitor)
	}
	writeData(writer, http.StatusOK, out)
}

func (api *server) getMonitor(writer http.ResponseWriter, request *http.Request) {
	if monitor, ok := api.loadMonitor(writer, request); ok {
		api.writeMonitor(writer, request, http.StatusOK, monitor)
	}
}

func (api *server) createMonitor(writer http.ResponseWriter, request *http.Request) {
	var in monitorInput
	if !readJSON(writer, request, &in) {
		return
	}
	monitor := db.Monitor{Interval: time.Minute, Timeout: 10 * time.Second, Retries: 2, Active: true}
	in.applyTo(&monitor)
	if message := validateMonitor(monitor); message != "" {
		writeError(writer, http.StatusBadRequest, message)
		return
	}

	monitor, err := api.db.CreateMonitor(request.Context(), monitor)
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	api.startChecks(writer, request, http.StatusCreated, monitor)
}

func (api *server) updateMonitor(writer http.ResponseWriter, request *http.Request) {
	monitor, ok := api.loadMonitor(writer, request)
	if !ok {
		return
	}
	var in monitorInput
	if !readJSON(writer, request, &in) {
		return
	}
	in.applyTo(&monitor)
	if message := validateMonitor(monitor); message != "" {
		writeError(writer, http.StatusBadRequest, message)
		return
	}

	updated, err := api.db.UpdateMonitor(request.Context(), monitor)
	if err != nil {
		api.dbError(writer, request, err, "monitor", monitor.ID)
		return
	}
	api.startChecks(writer, request, http.StatusOK, updated)
}

func (api *server) startChecks(writer http.ResponseWriter, request *http.Request, status int, monitor db.Monitor) {
	if err := api.checks.Set(monitor); err != nil {
		api.serverError(writer, request, err)
		return
	}
	api.writeMonitor(writer, request, status, monitor)
}

func (api *server) deleteMonitor(writer http.ResponseWriter, request *http.Request) {
	id, ok := pathID(writer, request)
	if !ok {
		return
	}
	if err := api.db.DeleteMonitor(request.Context(), id); err != nil {
		api.dbError(writer, request, err, "monitor", id)
		return
	}
	api.checks.Remove(id)
	api.stats.forget(id)
	writer.WriteHeader(http.StatusNoContent)
}

func (api *server) loadMonitor(writer http.ResponseWriter, request *http.Request) (db.Monitor, bool) {
	id, ok := pathID(writer, request)
	if !ok {
		return db.Monitor{}, false
	}
	monitor, err := api.db.GetMonitor(request.Context(), id)
	if err != nil {
		api.dbError(writer, request, err, "monitor", id)
		return db.Monitor{}, false
	}
	return monitor, true
}

func (api *server) writeMonitor(writer http.ResponseWriter, request *http.Request, status int, stored db.Monitor) {
	monitor, err := api.toMonitorJSON(request.Context(), stored, api.checks.Latest())
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	writeData(writer, status, monitor)
}
