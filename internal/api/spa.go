package api

import (
	"bytes"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

func webUI(files fs.FS, log *slog.Logger) http.Handler {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		log.Warn("web UI is not built: run `make ui` before `go build`")
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			http.Error(writer, "We Up: the web UI is not built. Run `make ui`, then rebuild the binary.",
				http.StatusServiceUnavailable)
		})
	}

	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			writer.Header().Set("Allow", "GET, HEAD")
			http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimPrefix(request.URL.Path, "/")
		isAsset := strings.HasPrefix(name, "assets/")
		if info, err := fs.Stat(files, name); err == nil && info.Mode().IsRegular() && name != "index.html" {
			if isAsset {
				writer.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(writer, request)
			return
		}
		// A missing asset is a 404: index.html in its place breaks the page
		// with a confusing MIME type error.
		if isAsset {
			http.NotFound(writer, request)
			return
		}

		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(writer, request, "index.html", time.Time{}, bytes.NewReader(index))
	})
}
