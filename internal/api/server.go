// Package api serves the REST API, the health check, and the embedded web UI.
//
// Handler panics need no middleware: net/http recovers them, logs them
// through http.Server.ErrorLog, and closes the connection.
package api

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// Checks is the part of the scheduler (*check.Scheduler) the API uses.
type Checks interface {
	Set(m db.Monitor) error                          // start, restart, or pause checks after a change
	Remove(id int64)                                 // stop checks for a deleted monitor
	Latest() map[int64]db.Heartbeat                  // newest heartbeat per monitor
	Recent(since time.Time) map[int64][]db.Heartbeat // in-memory heartbeats per monitor
}

// Alerts is the part of the alert sender (*alert.Sender) the API uses.
type Alerts interface {
	Test(ctx context.Context, wh db.Webhook) error // send one test alert now
}

// Options configures the handler.
type Options struct {
	DB     *db.DB
	Checks Checks
	Alerts Alerts
	UI     fs.FS // ui.Dist(); may lack index.html in dev builds
	Logger *slog.Logger
}

type server struct {
	db     *db.DB
	checks Checks
	alerts Alerts
	log    *slog.Logger
	logins *loginLimiter
	stats  *statsCache
}

// New returns the root HTTP handler. Every route is listed here, with the
// access it needs (see auth.go).
func New(opts Options) http.Handler {
	s := &server{
		db:     opts.DB,
		checks: opts.Checks,
		alerts: opts.Alerts,
		log:    opts.Logger,
		logins: newLoginLimiter(),
		stats:  newStatsCache(opts.DB),
	}
	if s.log == nil {
		s.log = slog.Default()
	}

	mux := http.NewServeMux()
	route := func(pattern string, need access, h http.HandlerFunc) {
		mux.Handle(pattern, s.require(need, h))
	}

	route("GET /healthz", public, s.healthz)

	route("GET /api/v1/auth/status", public, s.authStatus)
	route("POST /api/v1/auth/setup", public, s.setup)
	route("POST /api/v1/auth/login", public, s.login)
	route("POST /api/v1/auth/logout", public, s.logout)

	route("GET /api/v1/summary", readAccess, s.summary)
	route("GET /api/v1/heartbeats/recent", readAccess, s.recentHeartbeats)
	route("GET /api/v1/monitors", readAccess, s.listMonitors)
	route("POST /api/v1/monitors", writeAccess, s.createMonitor)
	route("GET /api/v1/monitors/{id}", readAccess, s.getMonitor)
	route("PATCH /api/v1/monitors/{id}", writeAccess, s.updateMonitor)
	route("DELETE /api/v1/monitors/{id}", writeAccess, s.deleteMonitor)
	route("GET /api/v1/monitors/{id}/heartbeats", readAccess, s.monitorHeartbeats)
	route("GET /api/v1/monitors/{id}/stats", readAccess, s.monitorStats)
	route("GET /api/v1/monitors/{id}/outages", readAccess, s.monitorOutages)

	// Webhook URLs often contain tokens, so even reading them needs write access.
	route("GET /api/v1/webhooks", writeAccess, s.listWebhooks)
	route("POST /api/v1/webhooks", writeAccess, s.createWebhook)
	route("PATCH /api/v1/webhooks/{id}", writeAccess, s.updateWebhook)
	route("DELETE /api/v1/webhooks/{id}", writeAccess, s.deleteWebhook)
	route("POST /api/v1/webhooks/{id}/test", writeAccess, s.testWebhook)

	route("GET /api/v1/api-keys", sessionOnly, s.listAPIKeys)
	route("POST /api/v1/api-keys", sessionOnly, s.createAPIKey)
	route("DELETE /api/v1/api-keys/{id}", sessionOnly, s.deleteAPIKey)

	// Anything else under /api/ is a JSON 404, never the web UI's index.html.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/", webUI(opts.UI, s.log))

	return securityHeaders(mux)
}

// healthz answers 200 "ok" when the database responds. Docker's
// HEALTHCHECK uses it (through `we-up healthcheck`).
func (s *server) healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.PingContext(ctx); err != nil {
		s.log.Warn("health check: database unreachable", "err", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte("ok\n"))
}

// contentSecurityPolicy allows only our own scripts, styles, and API calls.
// 'unsafe-inline' for styles covers Vue style bindings; scripts stay strict.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
