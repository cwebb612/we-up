package api

import (
	"bytes"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"
)

// spa serves the single-page app:
//   - A path that names a real file serves that file.
//   - A path with a file extension that does not exist is a 404
//     (a missing script must not come back as HTML).
//   - Any other path serves index.html, so client-side routes such as
//     /monitors/3 work on reload.
type spa struct {
	files fs.FS
	index []byte // nil when the UI is not built
}

func newSPA(files fs.FS, log *slog.Logger) *spa {
	s := &spa{files: files}
	if files == nil {
		return s
	}
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		log.Warn("web UI is not built: run `make ui` before `go build`")
		return s
	}
	s.index = index
	return s
}

// Hashed build output (Vite puts it in assets/) never changes for a given
// name, so browsers can cache it forever. index.html must always revalidate
// so a new release is picked up.
const (
	cacheImmutable = "public, max-age=31536000, immutable"
	cacheShort     = "public, max-age=3600"
	cacheNone      = "no-cache"
)

func (s *spa) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.index == nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte("We Up: the web UI is not built. Run `make ui`, then rebuild the binary.\n"))
		return
	}

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" || name == "index.html" {
		s.serveIndex(w, r)
		return
	}

	// Never serve dotfiles (such as dist/.gitkeep).
	if strings.HasPrefix(name, ".") || strings.Contains(name, "/.") {
		http.NotFound(w, r)
		return
	}

	if s.serveFile(w, r, name) {
		return
	}

	if path.Ext(name) != "" {
		http.NotFound(w, r)
		return
	}
	s.serveIndex(w, r)
}

func (s *spa) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", cacheNone)
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(s.index))
}

// serveFile serves name from the UI files. It returns false if name is not a
// regular file. (http.ServeFileFS is not used: it re-checks the raw request
// path and redirects */index.html, which the SPA handles itself.)
func (s *spa) serveFile(w http.ResponseWriter, r *http.Request, name string) bool {
	f, err := s.files.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	content, ok := f.(io.ReadSeeker)
	if !ok { // embed.FS files always seek; this guards other fs.FS types
		data, err := io.ReadAll(f)
		if err != nil {
			return false
		}
		content = bytes.NewReader(data)
	}

	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", cacheImmutable)
	} else {
		w.Header().Set("Cache-Control", cacheShort)
	}
	// ServeContent sets Content-Type from the extension and handles
	// Range and conditional requests.
	http.ServeContent(w, r, name, info.ModTime(), content)
	return true
}
