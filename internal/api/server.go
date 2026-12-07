// Package api serves the REST API, the health check, and the embedded web UI.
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
	Ping(ctx context.Context) error
}

// Options configures the handler.
type Options struct {
	DB     Pinger
	UI     fs.FS // built web UI (ui.Dist()); may lack index.html in dev builds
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

	// Every /api/ route is registered above this line. Anything else under
	// /api/ is a JSON 404, never the SPA's index.html.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	// "/" is registered for all methods (not "GET /") so that it does not
	// conflict with "/api/" in ServeMux; the SPA itself only allows GET/HEAD.
	mux.Handle("/", getOnly(newSPA(opts.UI, log)))

	return logAndRecover(log, securityHeaders(mux))
}

// healthz answers 200 "ok" when the database responds. Docker's
// HEALTHCHECK and uptime monitors (including We Up itself) can use it.
func healthz(db Pinger, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")

		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := db.Ping(ctx); err != nil {
			log.Warn("health check: database unreachable", "err", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte("database unavailable\n"))
			return
		}
		w.Write([]byte("ok\n"))
	})
}

// getOnly answers 405 for anything except GET and HEAD.
func getOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}
