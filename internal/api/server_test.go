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

func (f fakeDB) PingContext(context.Context) error { return f.err }

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

var builtUI = fstest.MapFS{
	"index.html":         {Data: []byte("<!doctype html><title>We Up</title>")},
	"favicon.svg":        {Data: []byte("<svg/>")},
	"assets/app-abc.js":  {Data: []byte("console.log(1)")},
	"assets/app-abc.css": {Data: []byte("body{}")},
}

func newTestServer(db fakeDB, ui fstest.MapFS) http.Handler {
	return New(Options{DB: db, UI: ui, Logger: quiet})
}

func do(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHealthz(t *testing.T) {
	if rec := do(newTestServer(fakeDB{}, builtUI), "GET", "/healthz"); rec.Code != 200 || rec.Body.String() != "ok\n" {
		t.Errorf("healthy: got %d %q", rec.Code, rec.Body.String())
	}
	broken := newTestServer(fakeDB{err: errors.New("disk gone")}, builtUI)
	if rec := do(broken, "GET", "/healthz"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("database down: got %d, want 503", rec.Code)
	}
}

func TestWebUIRouting(t *testing.T) {
	h := newTestServer(fakeDB{}, builtUI)
	const html, immutable = "<title>We Up", "public, max-age=31536000, immutable"

	cases := []struct {
		target, bodyHas, cache string
		code                   int
	}{
		{"/", html, "no-cache", 200},
		{"/index.html", html, "no-cache", 200},
		{"/monitors/3", html, "no-cache", 200},        // client route
		{"/monitors/nas.lan", html, "no-cache", 200},  // client route with a dot
		{"/settings/api-keys", html, "no-cache", 200}, // nested client route
		{"/assets", html, "no-cache", 200},            // a directory is not a file
		{"/assets/app-abc.js", "console.log", immutable, 200},
		{"/assets/app-abc.css", "body{}", immutable, 200},
		{"/favicon.svg", "<svg/>", "", 200},
		{"/assets/missing.js", "", "", 404}, // never HTML for a missing script
	}
	for _, c := range cases {
		rec := do(h, "GET", c.target)
		if rec.Code != c.code {
			t.Errorf("%s: status %d, want %d", c.target, rec.Code, c.code)
			continue
		}
		if !strings.Contains(rec.Body.String(), c.bodyHas) {
			t.Errorf("%s: body %q lacks %q", c.target, rec.Body.String(), c.bodyHas)
		}
		if got := rec.Header().Get("Cache-Control"); c.code == 200 && got != c.cache {
			t.Errorf("%s: Cache-Control %q, want %q", c.target, got, c.cache)
		}
	}

	if ct := do(h, "GET", "/assets/app-abc.js").Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("script Content-Type = %q", ct)
	}
}

func TestWebUIMethods(t *testing.T) {
	h := newTestServer(fakeDB{}, builtUI)
	if rec := do(h, "HEAD", "/"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD /: %d with %d body bytes, want 200 and no body", rec.Code, rec.Body.Len())
	}
	if rec := do(h, "POST", "/"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d, want 405", rec.Code)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	h := newTestServer(fakeDB{}, builtUI)
	for _, method := range []string{"GET", "POST", "DELETE"} {
		rec := do(h, method, "/api/v1/nope")
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); rec.Code != 404 || err != nil || body["error"] != "not found" {
			t.Errorf("%s: got %d %q, want 404 JSON error", method, rec.Code, rec.Body.String())
		}
	}
}

func TestUINotBuilt(t *testing.T) {
	h := newTestServer(fakeDB{}, fstest.MapFS{".gitkeep": {}})
	if rec := do(h, "GET", "/"); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "make ui") {
		t.Fatalf("got %d %q, want 503 with a build hint", rec.Code, rec.Body.String())
	}
	if rec := do(h, "GET", "/healthz"); rec.Code != 200 {
		t.Fatalf("healthz without a UI: %d", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newTestServer(fakeDB{}, builtUI)
	for _, target := range []string{"/", "/healthz", "/api/v1/nope"} {
		rec := do(h, "GET", target)
		for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
			if rec.Header().Get(name) == "" {
				t.Errorf("%s: missing %s", target, name)
			}
		}
	}
}
