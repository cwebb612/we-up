package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebhookLifecycle(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()

	created := expect[webhookJSON](t, a.do("POST", "/api/v1/webhooks",
		map[string]any{"name": "ntfy", "url": "https://ntfy.sh/my-topic", "secret": "s3cret"}, session(cookie)), 201)
	if !created.HasSecret || !created.Active {
		t.Fatalf("created = %+v, want has_secret and active", created)
	}
	path := "/api/v1/webhooks/" + itoa(created.ID)

	rec := a.do("GET", "/api/v1/webhooks", nil, session(cookie))
	if strings.Contains(rec.Body.String(), "s3cret") {
		t.Fatal("the secret appears in the list")
	}
	list := expect[[]webhookJSON](t, rec, 200)
	if len(list) != 1 || list[0].URL != "https://ntfy.sh/my-topic" {
		t.Fatalf("list = %+v", list)
	}

	updated := expect[webhookJSON](t, a.do("PATCH", path, map[string]any{"secret": "", "active": false}, session(cookie)), 200)
	if updated.HasSecret || updated.Active || updated.Name != "ntfy" {
		t.Fatalf("updated = %+v, want the secret removed, inactive, name kept", updated)
	}

	for _, bad := range []map[string]any{
		{"name": "", "url": "https://x"},
		{"name": "x", "url": "ntfy.sh/topic"},
		{"name": "x", "url": "https://x", "secret": strings.Repeat("s", 257)},
	} {
		if rec := a.do("POST", "/api/v1/webhooks", bad, session(cookie)); rec.Code != 400 {
			t.Errorf("%v: %d, want 400", bad, rec.Code)
		}
	}

	if rec := a.do("DELETE", path, nil, session(cookie)); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := a.do("PATCH", path, map[string]any{"name": "x"}, session(cookie)); rec.Code != 404 {
		t.Fatalf("patch deleted: %d, want 404", rec.Code)
	}
	if rec := a.do("DELETE", path, nil, session(cookie)); rec.Code != 404 {
		t.Fatalf("delete again: %d, want 404", rec.Code)
	}
}

func TestWebhookTest(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()

	var got []byte
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/missing") {
			http.NotFound(w, r)
		}
	}))
	defer receiver.Close()

	create := func(url string) string {
		wh := expect[webhookJSON](t, a.do("POST", "/api/v1/webhooks",
			map[string]any{"name": "hook", "url": url, "active": false}, session(cookie)), 201)
		return "/api/v1/webhooks/" + itoa(wh.ID) + "/test"
	}

	// An inactive webhook can be tested, so it can be checked before use.
	if rec := a.do("POST", create(receiver.URL+"/ok"), nil, session(cookie)); rec.Code != 204 {
		t.Fatalf("test: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(string(got), `"event":"test"`) {
		t.Fatalf("receiver got %s", got)
	}

	rec := a.do("POST", create(receiver.URL+"/missing"), nil, session(cookie))
	if rec.Code != 502 || errorOf(t, rec) != "webhook answered 404 Not Found: 404 page not found" {
		t.Fatalf("failing webhook: %d %s", rec.Code, rec.Body)
	}
	if rec := a.do("POST", "/api/v1/webhooks/999/test", nil, session(cookie)); rec.Code != 404 {
		t.Fatalf("missing webhook: %d", rec.Code)
	}
}
