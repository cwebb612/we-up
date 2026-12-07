package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

var builtUI = fstest.MapFS{
	"index.html":         {Data: []byte("<!doctype html><title>We Up</title>")},
	"favicon.svg":        {Data: []byte("<svg/>")},
	"assets/app-abc.js":  {Data: []byte("console.log(1)")},
	"assets/app-abc.css": {Data: []byte("body{}")},
	".gitkeep":           {},
	"assets/.hidden":     {Data: []byte("secret")},
}

func do(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHealthz(t *testing.T) {
	h := New(Options{DB: fakeDB{}, UI: builtUI, Logger: quiet})
	rec := do(t, h, "GET", "/healthz")
	if rec.Code != 200 || rec.Body.String() != "ok\n" {
		t.Fatalf("got %d %q, want 200 ok", rec.Code, rec.Body.String())
	}

	h = New(Options{DB: fakeDB{err: errors.New("disk gone")}, UI: builtUI, Logger: quiet})
	rec = do(t, h, "GET", "/healthz")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503 when the database fails", rec.Code)
	}
}

func TestSPARouting(t *testing.T) {
	h := New(Options{DB: fakeDB{}, UI: builtUI, Logger: quiet})

	cases := []struct {
		target    string
		code      int
		bodyHas   string
		cache     string
		typPrefix string
	}{
		{"/", 200, "<title>We Up", cacheNone, "text/html"},
		{"/index.html", 200, "<title>We Up", cacheNone, "text/html"},
		{"/monitors/3", 200, "<title>We Up", cacheNone, "text/html"},        // client route
		{"/settings/api-keys", 200, "<title>We Up", cacheNone, "text/html"}, // nested client route
		{"/assets/app-abc.js", 200, "console.log", cacheImmutable, "text/javascript"},
		{"/assets/app-abc.css", 200, "body{}", cacheImmutable, "text/css"},
		{"/favicon.svg", 200, "<svg/>", cacheShort, "image/svg+xml"},
		{"/assets/missing.js", 404, "", "", ""},                         // no HTML for missing files
		{"/../../etc/passwd", http.StatusTemporaryRedirect, "", "", ""}, // ServeMux cleans the path first
		{"/.gitkeep", 404, "", "", ""},
		{"/assets/.hidden", 404, "", "", ""},
		{"/assets", 200, "<title>We Up", cacheNone, "text/html"}, // directory → app route
	}
	for _, c := range cases {
		rec := do(t, h, "GET", c.target)
		if rec.Code != c.code {
			t.Errorf("%s: status %d, want %d", c.target, rec.Code, c.code)
			continue
		}
		if c.bodyHas != "" && !strings.Contains(rec.Body.String(), c.bodyHas) {
			t.Errorf("%s: body %q lacks %q", c.target, rec.Body.String(), c.bodyHas)
		}
		if c.cache != "" && rec.Header().Get("Cache-Control") != c.cache {
			t.Errorf("%s: Cache-Control %q, want %q", c.target, rec.Header().Get("Cache-Control"), c.cache)
		}
		if c.typPrefix != "" && !strings.HasPrefix(rec.Header().Get("Content-Type"), c.typPrefix) {
			t.Errorf("%s: Content-Type %q, want prefix %q", c.target, rec.Header().Get("Content-Type"), c.typPrefix)
		}
	}
}

func TestSPAHeadAndMethods(t *testing.T) {
	h := New(Options{DB: fakeDB{}, UI: builtUI, Logger: quiet})
	if rec := do(t, h, "HEAD", "/"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD /: %d with %d body bytes, want 200 and empty body", rec.Code, rec.Body.Len())
	}
	if rec := do(t, h, "POST", "/"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d, want 405", rec.Code)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	h := New(Options{DB: fakeDB{}, UI: builtUI, Logger: quiet})
	for _, method := range []string{"GET", "POST", "DELETE"} {
		rec := do(t, h, method, "/api/v1/nope")
		if rec.Code != 404 {
			t.Errorf("%s: status %d, want 404", method, rec.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] != "not found" {
			t.Errorf("%s: body %q, want JSON error", method, rec.Body.String())
		}
	}
}

func TestUINotBuilt(t *testing.T) {
	h := New(Options{DB: fakeDB{}, UI: fstest.MapFS{".gitkeep": {}}, Logger: quiet})
	rec := do(t, h, "GET", "/")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "make ui") {
		t.Fatalf("got %d %q, want 503 with build hint", rec.Code, rec.Body.String())
	}
	// The API and health check still work without a UI.
	if rec := do(t, h, "GET", "/healthz"); rec.Code != 200 {
		t.Fatalf("healthz without UI: %d", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := New(Options{DB: fakeDB{}, UI: builtUI, Logger: quiet})
	for _, target := range []string{"/", "/healthz", "/api/v1/nope"} {
		rec := do(t, h, "GET", target)
		for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
			if rec.Header().Get(name) == "" {
				t.Errorf("%s: missing %s", target, name)
			}
		}
	}
}

func TestPanicBecomes500(t *testing.T) {
	h := logAndRecover(quiet, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	rec := do(t, h, "GET", "/")
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "internal server error") {
		t.Fatalf("got %d %q, want 500 JSON error", rec.Code, rec.Body.String())
	}
}

func TestSPAStaysInsideFS(t *testing.T) {
	// ServeMux normally cleans paths before they reach the SPA. Call the SPA
	// directly with a dirty path to check it cleans the path itself too.
	s := newSPA(builtUI, quiet)
	req := httptest.NewRequest("GET", "/", nil)
	req.URL.Path = "/assets/../../../favicon.svg"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "<svg/>" {
		t.Fatalf("got %d %q, want favicon from the FS root", rec.Code, rec.Body.String())
	}
}
