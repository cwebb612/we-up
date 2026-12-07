package api

import (
	"errors"
	"fmt"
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
// current status from the newest heartbeat.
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

func toMonitorJSON(m db.Monitor, latest db.Heartbeat, hasLatest bool, uptime24h *float64) monitorJSON {
	out := monitorJSON{
		ID: m.ID, Name: m.Name, Type: m.Type, Target: m.Target,
		IntervalS: int64(m.Interval / time.Second), TimeoutS: int64(m.Timeout / time.Second),
		Retries: m.Retries, Keyword: m.Keyword, IgnoreTLS: m.IgnoreTLS, Active: m.Active,
		CertExpiresAt: m.CertExpiresAt, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
		Status:    statusOf(m, latest, hasLatest),
		Uptime24h: uptime24h,
	}
	if hasLatest {
		out.LastCheckAt = &latest.Time
		out.LatencyMs = latest.LatencyMs
		out.Message = latest.Message
	}
	return out
}

// statusOf is a monitor's status for the API. A monitor with no checks yet
// counts as pending.
func statusOf(m db.Monitor, latest db.Heartbeat, hasLatest bool) string {
	switch {
	case !m.Active:
		return "paused"
	case !hasLatest:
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
	set(&m.Name, in.Name, strings.TrimSpace)
	set(&m.Type, in.Type, strings.TrimSpace)
	set(&m.Target, in.Target, strings.TrimSpace)
	set(&m.Keyword, in.Keyword, nil)
	set(&m.IgnoreTLS, in.IgnoreTLS, nil)
	set(&m.Active, in.Active, nil)
	set(&m.Retries, in.Retries, nil)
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

// set copies *src into *dst when src is not nil, through clean if given.
func set[T any](dst *T, src *T, clean func(T) T) {
	if src == nil {
		return
	}
	*dst = *src
	if clean != nil {
		*dst = clean(*dst)
	}
}

// validateMonitor returns a message for the first invalid field, or "".
func validateMonitor(m db.Monitor) string {
	switch {
	case m.Name == "" || utf8.RuneCountInString(m.Name) > 100:
		return "name: must be 1 to 100 characters"
	case m.Type != db.TypeHTTP && m.Type != db.TypeTCP && m.Type != db.TypePing:
		return `type: must be "http", "tcp", or "ping"`
	case m.Interval < 10*time.Second || m.Interval > 24*time.Hour:
		return "interval_s: must be from 10 to 86400"
	case m.Timeout < time.Second || m.Timeout >= m.Interval:
		return "timeout_s: must be at least 1 and less than interval_s"
	case m.Retries < 0 || m.Retries > 10:
		return "retries: must be from 0 to 10"
	}
	return validateTarget(m.Type, m.Target)
}

func validateTarget(typ, target string) string {
	switch typ {
	case db.TypeHTTP:
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "target: must be an http:// or https:// URL"
		}
	case db.TypeTCP:
		host, port, err := net.SplitHostPort(target)
		n, portErr := strconv.Atoi(port)
		if err != nil || host == "" || portErr != nil || n < 1 || n > 65535 {
			return "target: must be host:port, for example nas.lan:22"
		}
	case db.TypePing:
		isIP := net.ParseIP(target) != nil
		if target == "" || strings.ContainsAny(target, "/ \t") || (!isIP && strings.Contains(target, ":")) {
			return "target: must be a host name or IP address, for example nas.lan"
		}
	}
	return ""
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
		uptime, err := s.uptime24h(r, m.ID)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		hb, ok := latest[m.ID]
		out = append(out, toMonitorJSON(m, hb, ok, uptime))
	}
	writeData(w, http.StatusOK, out)
}

func (s *server) getMonitor(w http.ResponseWriter, r *http.Request) {
	m, ok := s.loadMonitor(w, r)
	if !ok {
		return
	}
	s.writeMonitor(w, r, http.StatusOK, m)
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
	if err := s.checks.Set(m); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.writeMonitor(w, r, http.StatusCreated, m)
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
		m.CertExpiresAt = nil // it belonged to the old target
	}

	m, err := s.db.UpdateMonitor(r.Context(), m)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.checks.Set(m); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.writeMonitor(w, r, http.StatusOK, m)
}

func (s *server) deleteMonitor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := s.db.DeleteMonitor(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("monitor %d not found", id))
		return
	}
	if err != nil {
		s.serverError(w, r, err)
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
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("monitor %d not found", id))
		return db.Monitor{}, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return db.Monitor{}, false
	}
	return m, true
}

func (s *server) writeMonitor(w http.ResponseWriter, r *http.Request, status int, m db.Monitor) {
	uptime, err := s.uptime24h(r, m.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	hb, ok := s.checks.Latest()[m.ID]
	writeData(w, status, toMonitorJSON(m, hb, ok, uptime))
}

func (s *server) uptime24h(r *http.Request, monitorID int64) (*float64, error) {
	st, err := s.stats.get(r.Context(), monitorID, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	return st.Uptime(), nil
}
