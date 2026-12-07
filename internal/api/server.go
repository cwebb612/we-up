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
)

// Pinger reports whether the database is reachable. *db.DB implements it.
type Pinger interface {
	PingContext(ctx context.Context) error
}

// Options configures the handler.
type Options struct {
	DB     Pinger
	UI     fs.FS // ui.Dist(); may lack index.html in dev builds
	Logger *slog.Logger
}

// New returns the root HTTP handler.
func New(opts Options) http.Handler {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}

	mux := http.NewServeMux()
	mux.Handle("GET /healthz", healthz(opts.DB, log))

	// Register every /api/ route above this line. Anything else under /api/
	// is a JSON 404, never the web UI's index.html.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/", webUI(opts.UI, log))

	return securityHeaders(mux)
}

// healthz answers 200 "ok" when the database responds. Docker's
// HEALTHCHECK uses it (through `we-up healthcheck`).
func healthz(db Pinger, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			log.Warn("health check: database unreachable", "err", err)
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok\n"))
	})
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
