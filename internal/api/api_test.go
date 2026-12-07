package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/cwebb612/we-up/internal/alert"
	"github.com/cwebb612/we-up/internal/db"
)

// fakeChecks records what the API asks of the scheduler.
type fakeChecks struct {
	mu      sync.Mutex
	set     []db.Monitor
	removed []int64
	latest  map[int64]db.Heartbeat
	recent  map[int64][]db.Heartbeat
}

func (f *fakeChecks) Set(m db.Monitor) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set = append(f.set, m)
	return nil
}

func (f *fakeChecks) Remove(id int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
}

func (f *fakeChecks) Latest() map[int64]db.Heartbeat { return f.latest }

func (f *fakeChecks) Recent(since time.Time) map[int64][]db.Heartbeat {
	out := map[int64][]db.Heartbeat{}
	for id, beats := range f.recent {
		for _, hb := range beats {
			if hb.Time.After(since) {
				out[id] = append(out[id], hb)
			}
		}
	}
	return out
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestMain(m *testing.M) {
	bcryptCost = bcrypt.MinCost // real cost makes every login take ~100 ms
	os.Exit(m.Run())
}

var builtUI = fstest.MapFS{
	"index.html":         {Data: []byte("<!doctype html><title>We Up</title>")},
	"favicon.svg":        {Data: []byte("<svg/>")},
	"assets/app-abc.js":  {Data: []byte("console.log(1)")},
	"assets/app-abc.css": {Data: []byte("body{}")},
}

// testAPI is the real handler over a real SQLite file in a temp dir.
type testAPI struct {
	t      *testing.T
	h      http.Handler
	db     *db.DB
	checks *fakeChecks
}

func newTestAPI(t *testing.T) *testAPI {
	return newTestAPIWithUI(t, builtUI)
}

func newTestAPIWithUI(t *testing.T, ui fstest.MapFS) *testAPI {
	t.Helper()
	d, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	checks := &fakeChecks{latest: map[int64]db.Heartbeat{}}
	alerts := alert.New(d, alert.Options{Logger: quiet, UserAgent: "we-up/test"})
	alerts.Start(context.Background())
	t.Cleanup(alerts.Stop)
	h := New(Options{DB: d, Checks: checks, Alerts: alerts, UI: ui, Logger: quiet})
	return &testAPI{t: t, h: h, db: d, checks: checks}
}

// auth adds credentials to a request: a session cookie or an API key.
type auth func(*http.Request)

func session(c *http.Cookie) auth { return func(r *http.Request) { r.AddCookie(c) } }
func bearer(key string) auth {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+key) }
}

// do sends a request. A non-nil body is sent as JSON.
func (a *testAPI) do(method, path string, body any, auths ...auth) *httptest.ResponseRecorder {
	a.t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, add := range auths {
		add(req)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

// expect checks the status code and decodes {"data": ...} into a T.
func expect[T any](t *testing.T, rec *httptest.ResponseRecorder, code int) T {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("status %d, want %d; body: %s", rec.Code, code, rec.Body.String())
	}
	var body struct{ Data T }
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
	}
	return body.Data
}

// errorOf returns the "error" message of a response.
func errorOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct{ Error string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	return body.Error
}

// setup creates the admin account and returns its session cookie.
func (a *testAPI) setup() *http.Cookie {
	a.t.Helper()
	rec := a.do("POST", "/api/v1/auth/setup", credentials{"admin", "correct horse"})
	expect[any](a.t, rec, http.StatusCreated)
	return sessionFrom(a.t, rec)
}

func sessionFrom(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			return c
		}
	}
	t.Fatal("no session cookie in the response")
	return nil
}

// newKey creates an API key through the API and returns the full key.
func (a *testAPI) newKey(cookie *http.Cookie, readOnly bool) string {
	a.t.Helper()
	k := expect[apiKeyJSON](a.t, a.do("POST", "/api/v1/api-keys", map[string]any{"name": "script", "read_only": readOnly}, session(cookie)), http.StatusCreated)
	return k.Key
}

// createMonitor creates a monitor through the API.
func (a *testAPI) createMonitor(cookie *http.Cookie, body map[string]any) monitorJSON {
	a.t.Helper()
	return expect[monitorJSON](a.t, a.do("POST", "/api/v1/monitors", body, session(cookie)), http.StatusCreated)
}
