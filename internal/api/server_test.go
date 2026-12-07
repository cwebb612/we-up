package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHealthz(t *testing.T) {
	a := newTestAPI(t)
	if rec := a.do("GET", "/healthz", nil); rec.Code != 200 || rec.Body.String() != "ok\n" {
		t.Errorf("healthy: got %d %q", rec.Code, rec.Body.String())
	}
	a.db.Close()
	if rec := a.do("GET", "/healthz", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("database closed: got %d, want 503", rec.Code)
	}
}

func TestWebUIRouting(t *testing.T) {
	a := newTestAPI(t)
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
		rec := a.do("GET", c.target, nil)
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

	if ct := a.do("GET", "/assets/app-abc.js", nil).Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Errorf("script Content-Type = %q", ct)
	}
}

func TestWebUIMethods(t *testing.T) {
	a := newTestAPI(t)
	if rec := a.do("HEAD", "/", nil); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD /: %d with %d body bytes, want 200 and no body", rec.Code, rec.Body.Len())
	}
	if rec := a.do("POST", "/", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d, want 405", rec.Code)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	a := newTestAPI(t)
	for _, method := range []string{"GET", "POST", "DELETE"} {
		rec := a.do(method, "/api/v1/nope", nil)
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); rec.Code != 404 || err != nil || body["error"] != "not found" {
			t.Errorf("%s: got %d %q, want 404 JSON error", method, rec.Code, rec.Body.String())
		}
	}
}

func TestUINotBuilt(t *testing.T) {
	a := newTestAPIWithUI(t, fstest.MapFS{".gitkeep": {}})
	if rec := a.do("GET", "/", nil); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "make ui") {
		t.Fatalf("got %d %q, want 503 with a build hint", rec.Code, rec.Body.String())
	}
	if rec := a.do("GET", "/healthz", nil); rec.Code != 200 {
		t.Fatalf("healthz without a UI: %d", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	a := newTestAPI(t)
	for _, target := range []string{"/", "/healthz", "/api/v1/nope"} {
		rec := a.do("GET", target, nil)
		for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
			if rec.Header().Get(name) == "" {
				t.Errorf("%s: missing %s", target, name)
			}
		}
	}
}
