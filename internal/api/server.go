package api

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

type Checks interface {
	Set(monitor db.Monitor) error
	Remove(id int64)
	Latest() map[int64]db.Heartbeat
	Recent(since time.Time) map[int64][]db.Heartbeat
}

type Alerts interface {
	Test(ctx context.Context, webhook db.Webhook) error
}

type Options struct {
	DB     *db.DB
	Checks Checks
	Alerts Alerts
	UI     fs.FS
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

func New(options Options) http.Handler {
	api := &server{
		db:     options.DB,
		checks: options.Checks,
		alerts: options.Alerts,
		log:    options.Logger,
		logins: newLoginLimiter(),
		stats:  newStatsCache(options.DB),
	}
	if api.log == nil {
		api.log = slog.Default()
	}

	mux := http.NewServeMux()
	route := func(pattern string, need access, next http.HandlerFunc) {
		mux.Handle(pattern, api.require(need, next))
	}

	route("GET /healthz", public, api.healthz)

	route("GET /api/v1/auth/status", public, api.authStatus)
	route("POST /api/v1/auth/setup", public, api.setup)
	route("POST /api/v1/auth/login", public, api.login)
	route("POST /api/v1/auth/logout", public, api.logout)

	route("GET /api/v1/summary", readAccess, api.summary)
	route("GET /api/v1/heartbeats/recent", readAccess, api.recentHeartbeats)
	route("GET /api/v1/monitors", readAccess, api.listMonitors)
	route("POST /api/v1/monitors", writeAccess, api.createMonitor)
	route("GET /api/v1/monitors/{id}", readAccess, api.getMonitor)
	route("PATCH /api/v1/monitors/{id}", writeAccess, api.updateMonitor)
	route("DELETE /api/v1/monitors/{id}", writeAccess, api.deleteMonitor)
	route("GET /api/v1/monitors/{id}/heartbeats", readAccess, api.monitorHeartbeats)
	route("GET /api/v1/monitors/{id}/stats", readAccess, api.monitorStats)
	route("GET /api/v1/monitors/{id}/outages", readAccess, api.monitorOutages)
	route("GET /api/v1/monitors/{id}/latency", readAccess, api.monitorLatency)

	// Webhook URLs often contain tokens, so even reading them needs write access.
	route("GET /api/v1/webhooks", writeAccess, api.listWebhooks)
	route("POST /api/v1/webhooks", writeAccess, api.createWebhook)
	route("PATCH /api/v1/webhooks/{id}", writeAccess, api.updateWebhook)
	route("DELETE /api/v1/webhooks/{id}", writeAccess, api.deleteWebhook)
	route("POST /api/v1/webhooks/{id}/test", writeAccess, api.testWebhook)

	route("GET /api/v1/api-keys", sessionOnly, api.listAPIKeys)
	route("POST /api/v1/api-keys", sessionOnly, api.createAPIKey)
	route("DELETE /api/v1/api-keys/{id}", sessionOnly, api.deleteAPIKey)

	mux.HandleFunc("/api/", func(writer http.ResponseWriter, request *http.Request) {
		writeError(writer, http.StatusNotFound, "not found")
	})
	mux.Handle("/", webUI(options.UI, api.log))

	return securityHeaders(mux)
}

func (api *server) healthz(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()
	if err := api.db.PingContext(ctx); err != nil {
		api.log.Warn("health check: database unreachable", "err", err)
		http.Error(writer, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Write([]byte("ok\n"))
}

// 'unsafe-inline' styles are for Vue style bindings; scripts stay strict.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		header := writer.Header()
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(writer, request)
	})
}
