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

type fakeChecks struct {
	mu      sync.Mutex
	set     []db.Monitor
	removed []int64
	latest  map[int64]db.Heartbeat
	recent  map[int64][]db.Heartbeat
}

func (fake *fakeChecks) Set(monitor db.Monitor) error {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.set = append(fake.set, monitor)
	return nil
}

func (fake *fakeChecks) Remove(id int64) {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	fake.removed = append(fake.removed, id)
}

func (fake *fakeChecks) Latest() map[int64]db.Heartbeat { return fake.latest }

func (fake *fakeChecks) Recent(since time.Time) map[int64][]db.Heartbeat {
	out := map[int64][]db.Heartbeat{}
	for id, beats := range fake.recent {
		for _, heartbeat := range beats {
			if heartbeat.Time.After(since) {
				out[id] = append(out[id], heartbeat)
			}
		}
	}
	return out
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestMain(m *testing.M) {
	bcryptCost = bcrypt.MinCost
	os.Exit(m.Run())
}

var builtUI = fstest.MapFS{
	"index.html":         {Data: []byte("<!doctype html><title>We Up</title>")},
	"favicon.svg":        {Data: []byte("<svg/>")},
	"assets/app-abc.js":  {Data: []byte("console.log(1)")},
	"assets/app-abc.css": {Data: []byte("body{}")},
}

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
	database, err := db.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	checks := &fakeChecks{latest: map[int64]db.Heartbeat{}}
	alerts := alert.New(database, alert.Options{Logger: quiet, UserAgent: "we-up/test"})
	alerts.Start(context.Background())
	t.Cleanup(alerts.Stop)
	handler := New(Options{DB: database, Checks: checks, Alerts: alerts, UI: ui, Logger: quiet})
	return &testAPI{t: t, h: handler, db: database, checks: checks}
}

type auth func(*http.Request)

func session(cookie *http.Cookie) auth {
	return func(request *http.Request) { request.AddCookie(cookie) }
}
func bearer(key string) auth {
	return func(request *http.Request) { request.Header.Set("Authorization", "Bearer "+key) }
}

func (app *testAPI) do(method, path string, body any, auths ...auth) *httptest.ResponseRecorder {
	app.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			app.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, path, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for _, add := range auths {
		add(request)
	}
	recorder := httptest.NewRecorder()
	app.h.ServeHTTP(recorder, request)
	return recorder
}

func expect[T any](t *testing.T, recorder *httptest.ResponseRecorder, code int) T {
	t.Helper()
	if recorder.Code != code {
		t.Fatalf("status %d, want %d; body: %s", recorder.Code, code, recorder.Body.String())
	}
	var body struct{ Data T }
	if recorder.Body.Len() > 0 {
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v", recorder.Body.String(), err)
		}
	}
	return body.Data
}

func errorOf(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct{ Error string }
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", recorder.Body.String(), err)
	}
	return body.Error
}

func (app *testAPI) setup() *http.Cookie {
	app.t.Helper()
	recorder := app.do("POST", "/api/v1/auth/setup", credentials{"admin", "correct horse"})
	expect[any](app.t, recorder, http.StatusCreated)
	return sessionFrom(app.t, recorder)
}

func sessionFrom(t *testing.T, recorder *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == sessionCookie && cookie.Value != "" {
			return cookie
		}
	}
	t.Fatal("no session cookie in the response")
	return nil
}

func (app *testAPI) newKey(cookie *http.Cookie, readOnly bool) string {
	app.t.Helper()
	key := expect[apiKeyJSON](app.t, app.do("POST", "/api/v1/api-keys", map[string]any{"name": "script", "read_only": readOnly}, session(cookie)), http.StatusCreated)
	return key.Key
}

func (app *testAPI) createMonitor(cookie *http.Cookie, body map[string]any) monitorJSON {
	app.t.Helper()
	return expect[monitorJSON](app.t, app.do("POST", "/api/v1/monitors", body, session(cookie)), http.StatusCreated)
}
