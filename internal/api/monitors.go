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

// monitorJSON is a monitor as the API shows it: its settings plus its
// current state from the newest heartbeat.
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

	Status      string     `json:"status"` // up, down, pending, or paused
	LastCheckAt *time.Time `json:"last_check_at"`
	LatencyMs   *int64     `json:"latency_ms"`
	Message     string     `json:"message"`
	Uptime24h   *float64   `json:"uptime_24h"`
}

// toMonitorJSON combines m with its newest heartbeat (from latest, the
// scheduler's map) and its 24 h uptime.
func (s *server) toMonitorJSON(ctx context.Context, m db.Monitor, latest map[int64]db.Heartbeat) (monitorJSON, error) {
	stats, err := s.stats.get(ctx, m.ID, 24*time.Hour)
	if err != nil {
		return monitorJSON{}, err
	}
	hb := latestOf(latest, m.ID)
	out := monitorJSON{
		ID: m.ID, Name: m.Name, Type: m.Type, Target: m.Target,
		IntervalS: int64(m.Interval / time.Second), TimeoutS: int64(m.Timeout / time.Second),
		Retries: m.Retries, Keyword: m.Keyword, IgnoreTLS: m.IgnoreTLS, Active: m.Active,
		CertExpiresAt: m.CertExpiresAt, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
		Status:    statusOf(m, hb),
		Uptime24h: stats.Uptime(),
	}
	if hb != nil {
		out.LastCheckAt, out.LatencyMs, out.Message = &hb.Time, hb.LatencyMs, hb.Message
	}
	return out, nil
}

// latestOf returns a monitor's newest heartbeat, or nil before its first check.
func latestOf(latest map[int64]db.Heartbeat, monitorID int64) *db.Heartbeat {
	if hb, ok := latest[monitorID]; ok {
		return &hb
	}
	return nil
}

// statusOf is a monitor's status for the API. A monitor with no checks yet
// counts as pending.
func statusOf(m db.Monitor, latest *db.Heartbeat) string {
	switch {
	case !m.Active:
		return "paused"
	case latest == nil:
		return db.StatusPending.String()
	default:
		return latest.Status.String()
	}
}

// monitorInput is the body of POST and PATCH. A nil field is "not given":
// POST uses the default, PATCH keeps the current value.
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

func (in monitorInput) applyTo(m *db.Monitor) {
	setTrimmed(&m.Name, in.Name)
	setTrimmed(&m.Type, in.Type)
	setTrimmed(&m.Target, in.Target)
	set(&m.Keyword, in.Keyword)
	set(&m.IgnoreTLS, in.IgnoreTLS)
	set(&m.Active, in.Active)
	set(&m.Retries, in.Retries)
	if in.IntervalS != nil {
		m.Interval = time.Duration(*in.IntervalS) * time.Second
	}
	if in.TimeoutS != nil {
		m.Timeout = time.Duration(*in.TimeoutS) * time.Second
	}
	if m.Type != db.TypeHTTP { // these apply only to HTTP checks
		m.Keyword, m.IgnoreTLS = "", false
	}
}

// set copies *src into *dst when src is not nil (the field was given).
func set[T any](dst, src *T) {
	if src != nil {
		*dst = *src
	}
}

// setTrimmed is set for strings, without surrounding spaces.
func setTrimmed(dst, src *string) {
	if src != nil {
		*dst = strings.TrimSpace(*src)
	}
}

// validName returns an error message unless name is 1 to 100 characters.
func validName(name string) string {
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return "name: must be 1 to 100 characters"
	}
	return ""
}

// isHTTPURL reports whether s is an absolute http:// or https:// URL.
func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// validateMonitor returns a message for the first invalid field, or "".
func validateMonitor(m db.Monitor) string {
	if msg := validName(m.Name); msg != "" {
		return msg
	}
	switch {
	case m.Type != db.TypeHTTP && m.Type != db.TypeTCP && m.Type != db.TypePing:
		return `type: must be "http", "tcp", or "ping"`
	case m.Interval < 10*time.Second || m.Interval > 24*time.Hour:
		return "interval_s: must be from 10 to 86400"
	case m.Timeout < time.Second || m.Timeout >= m.Interval:
		return "timeout_s: must be at least 1 and less than interval_s"
	case m.Retries < 0 || m.Retries > 10:
		return "retries: must be from 0 to 10"
	case m.Type == db.TypeHTTP && !isHTTPURL(m.Target):
		return "target: must be an http:// or https:// URL"
	case m.Type == db.TypeTCP && !isHostPort(m.Target):
		return "target: must be host:port, for example nas.lan:22"
	case m.Type == db.TypePing && !isHost(m.Target):
		return "target: must be a host name or IP address, for example nas.lan"
	}
	return ""
}

func isHostPort(s string) bool {
	host, port, err := net.SplitHostPort(s)
	n, portErr := strconv.Atoi(port)
	return err == nil && host != "" && portErr == nil && n >= 1 && n <= 65535
}

// isHost accepts a host name or an IP address (IPv6 without brackets).
func isHost(s string) bool {
	if net.ParseIP(s) != nil {
		return true
	}
	return s != "" && !strings.ContainsAny(s, ":/ \t")
}

func (s *server) listMonitors(w http.ResponseWriter, r *http.Request) {
	monitors, err := s.db.ListMonitors(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	latest := s.checks.Latest()
	out := make([]monitorJSON, 0, len(monitors))
	for _, m := range monitors {
		v, err := s.toMonitorJSON(r.Context(), m, latest)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		out = append(out, v)
	}
	writeData(w, http.StatusOK, out)
}

func (s *server) getMonitor(w http.ResponseWriter, r *http.Request) {
	if m, ok := s.loadMonitor(w, r); ok {
		s.writeMonitor(w, r, http.StatusOK, m)
	}
}

func (s *server) createMonitor(w http.ResponseWriter, r *http.Request) {
	var in monitorInput
	if !readJSON(w, r, &in) {
		return
	}
	m := db.Monitor{Interval: time.Minute, Timeout: 10 * time.Second, Retries: 2, Active: true}
	in.applyTo(&m)
	if msg := validateMonitor(m); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	m, err := s.db.CreateMonitor(r.Context(), m)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.startChecks(w, r, http.StatusCreated, m)
}

func (s *server) updateMonitor(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMonitor(w, r)
	if !ok {
		return
	}
	var in monitorInput
	if !readJSON(w, r, &in) {
		return
	}
	old := m
	in.applyTo(&m)
	if msg := validateMonitor(m); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if m.Type != old.Type || m.Target != old.Target {
		m.CertExpiresAt, m.CertAlertDays = nil, 0 // they belonged to the old target
	}

	m, err := s.db.UpdateMonitor(r.Context(), m)
	if err != nil {
		s.dbError(w, r, err, "monitor", old.ID)
		return
	}
	s.startChecks(w, r, http.StatusOK, m)
}

// startChecks tells the scheduler about a created or changed monitor and
// answers with the monitor.
func (s *server) startChecks(w http.ResponseWriter, r *http.Request, status int, m db.Monitor) {
	if err := s.checks.Set(m); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.writeMonitor(w, r, status, m)
}

func (s *server) deleteMonitor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteMonitor(r.Context(), id); err != nil {
		s.dbError(w, r, err, "monitor", id)
		return
	}
	s.checks.Remove(id)
	s.stats.forget(id)
	w.WriteHeader(http.StatusNoContent)
}

// loadMonitor reads the monitor named by {id}. On failure it writes the
// error response and returns false.
func (s *server) loadMonitor(w http.ResponseWriter, r *http.Request) (db.Monitor, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return db.Monitor{}, false
	}
	m, err := s.db.GetMonitor(r.Context(), id)
	if err != nil {
		s.dbError(w, r, err, "monitor", id)
		return db.Monitor{}, false
	}
	return m, true
}

func (s *server) writeMonitor(w http.ResponseWriter, r *http.Request, status int, m db.Monitor) {
	v, err := s.toMonitorJSON(r.Context(), m, s.checks.Latest())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeData(w, status, v)
}
