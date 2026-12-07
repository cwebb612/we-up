package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHealthz(t *testing.T) {
	app := newTestAPI(t)
	if rec := app.do("GET", "/healthz", nil); rec.Code != 200 || rec.Body.String() != "ok\n" {
		t.Errorf("healthy: got %d %q", rec.Code, rec.Body.String())
	}
	app.db.Close()
	if rec := app.do("GET", "/healthz", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("database closed: got %d, want 503", rec.Code)
	}
}

func TestWebUIRouting(t *testing.T) {
	app := newTestAPI(t)
	const html, immutable = "<title>We Up", "public, max-age=31536000, immutable"

	cases := []struct {
		target, bodyHas, cache string
		code                   int
	}{
		{"/", html, "no-cache", 200},
		{"/index.html", html, "no-cache", 200},
		{"/monitors/3", html, "no-cache", 200},
		{"/monitors/nas.lan", html, "no-cache", 200},
		{"/settings/api-keys", html, "no-cache", 200},
		{"/assets", html, "no-cache", 200},
		{"/assets/app-abc.js", "console.log", immutable, 200},
		{"/assets/app-abc.css", "body{}", immutable, 200},
		{"/favicon.svg", "<svg/>", "", 200},
		{"/assets/missing.js", "", "", 404},
	}
	for _, test := range cases {
		rec := app.do("GET", test.target, nil)
		if rec.Code != test.code {
			t.Errorf("%s: status %d, want %d", test.target, rec.Code, test.code)
			continue
		}
		if !strings.Contains(rec.Body.String(), test.bodyHas) {
			t.Errorf("%s: body %q lacks %q", test.target, rec.Body.String(), test.bodyHas)
		}
		if got := rec.Header().Get("Cache-Control"); test.code == 200 && got != test.cache {
			t.Errorf("%s: Cache-Control %q, want %q", test.target, got, test.cache)
		}
	}

	if contentType := app.do("GET", "/assets/app-abc.js", nil).Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/javascript") {
		t.Errorf("script Content-Type = %q", contentType)
	}
}

func TestWebUIMethods(t *testing.T) {
	app := newTestAPI(t)
	if rec := app.do("HEAD", "/", nil); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD /: %d with %d body bytes, want 200 and no body", rec.Code, rec.Body.Len())
	}
	if rec := app.do("POST", "/", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d, want 405", rec.Code)
	}
}

func TestUnknownAPIRouteIsJSON404(t *testing.T) {
	app := newTestAPI(t)
	for _, method := range []string{"GET", "POST", "DELETE"} {
		rec := app.do(method, "/api/v1/nope", nil)
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); rec.Code != 404 || err != nil || body["error"] != "not found" {
			t.Errorf("%s: got %d %q, want 404 JSON error", method, rec.Code, rec.Body.String())
		}
	}
}

func TestUINotBuilt(t *testing.T) {
	app := newTestAPIWithUI(t, fstest.MapFS{".gitkeep": {}})
	if rec := app.do("GET", "/", nil); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "make ui") {
		t.Fatalf("got %d %q, want 503 with a build hint", rec.Code, rec.Body.String())
	}
	if rec := app.do("GET", "/healthz", nil); rec.Code != 200 {
		t.Fatalf("healthz without a UI: %d", rec.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	app := newTestAPI(t)
	for _, target := range []string{"/", "/healthz", "/api/v1/nope"} {
		rec := app.do("GET", target, nil)
		for _, name := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
			if rec.Header().Get(name) == "" {
				t.Errorf("%s: missing %s", target, name)
			}
		}
	}
}
