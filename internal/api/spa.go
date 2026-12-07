package api

import (
	"bytes"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// webUI serves the built single-page app:
//   - A file that exists is served as it is. Files in assets/ have a content
//     hash in their names, so browsers may cache them forever.
//   - A missing file in assets/ is a 404, so a missing script never comes
//     back as HTML.
//   - Any other path gets index.html, so client-side routes such as
//     /monitors/3 work on reload.
func webUI(files fs.FS, log *slog.Logger) http.Handler {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		log.Warn("web UI is not built: run `make ui` before `go build`")
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "We Up: the web UI is not built. Run `make ui`, then rebuild the binary.",
				http.StatusServiceUnavailable)
		})
	}

	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(r.URL.Path, "/")
		isAsset := strings.HasPrefix(name, "assets/")
		if info, err := fs.Stat(files, name); err == nil && info.Mode().IsRegular() && name != "index.html" {
			if isAsset {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		if isAsset {
			http.NotFound(w, r)
			return
		}

		// index.html must revalidate so a new release is picked up at once.
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
