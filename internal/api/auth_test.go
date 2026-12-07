package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestSetupLoginLogout(t *testing.T) {
	a := newTestAPI(t)

	st := expect[map[string]any](t, a.do("GET", "/api/v1/auth/status", nil), 200)
	if st["setup_required"] != true || st["logged_in"] != false {
		t.Fatalf("status before setup = %v", st)
	}

	cookie := a.setup()
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge <= 0 {
		t.Errorf("session cookie = %+v, want HttpOnly, SameSite=Strict, and a lifetime", cookie)
	}
	st = expect[map[string]any](t, a.do("GET", "/api/v1/auth/status", nil, session(cookie)), 200)
	if st["setup_required"] != false || st["logged_in"] != true || st["username"] != "admin" {
		t.Fatalf("status after setup = %v", st)
	}

	if rec := a.do("POST", "/api/v1/auth/setup", credentials{"other", "password123"}); rec.Code != http.StatusConflict {
		t.Fatalf("second setup: %d, want 409", rec.Code)
	}

	if rec := a.do("POST", "/api/v1/auth/login", credentials{"admin", "wrong password"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d, want 401", rec.Code)
	}
	if rec := a.do("POST", "/api/v1/auth/login", credentials{"nobody", "correct horse"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong username: %d, want 401", rec.Code)
	}
	rec := a.do("POST", "/api/v1/auth/login", credentials{" admin ", "correct horse"})
	expect[any](t, rec, 200)
	second := sessionFrom(t, rec)

	rec = a.do("POST", "/api/v1/auth/logout", nil, session(second))
	if rec.Code != http.StatusNoContent || rec.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatalf("logout: %d, cookie %+v; want 204 and a deleted cookie", rec.Code, rec.Result().Cookies())
	}
	if rec := a.do("GET", "/api/v1/monitors", nil, session(second)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after logout: %d, want 401", rec.Code)
	}
	if rec := a.do("GET", "/api/v1/monitors", nil, session(cookie)); rec.Code != 200 {
		t.Fatalf("other session after logout: %d, want 200", rec.Code)
	}
}

func TestSetupValidation(t *testing.T) {
	a := newTestAPI(t)
	cases := []struct {
		creds credentials
		want  string
	}{
		{credentials{"", "password123"}, "username"},
		{credentials{"admin", "short"}, "at least 8"},
		{credentials{"admin", strings.Repeat("x", 73)}, "at most 72"},
	}
	for _, c := range cases {
		rec := a.do("POST", "/api/v1/auth/setup", c.creds)
		if rec.Code != 400 || !strings.Contains(errorOf(t, rec), c.want) {
			t.Errorf("%+v: %d %q, want 400 mentioning %q", c.creds, rec.Code, rec.Body.String(), c.want)
		}
	}
}

func TestLoginRateLimit(t *testing.T) {
	a := newTestAPI(t)
	a.setup()
	for range maxFailedLogins {
		a.do("POST", "/api/v1/auth/login", credentials{"admin", "guess"})
	}
	// Even the right password is refused until the minute is over.
	if rec := a.do("POST", "/api/v1/auth/login", credentials{"admin", "correct horse"}); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d failures: %d, want 429", maxFailedLogins, rec.Code)
	}
}

func TestAccessLevels(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()
	readKey := a.newKey(cookie, true)
	fullKey := a.newKey(cookie, false)
	monitor := map[string]any{"name": "NAS", "type": "ping", "target": "nas.lan"}

	cases := []struct {
		name   string
		method string
		path   string
		body   any
		auth   []auth
		code   int
	}{
		{"no credentials", "GET", "/api/v1/monitors", nil, nil, 401},
		{"bad key", "GET", "/api/v1/monitors", nil, []auth{bearer("wu_00000000_nope")}, 401},
		{"malformed key", "GET", "/api/v1/monitors", nil, []auth{bearer("hunter2")}, 401},
		{"not bearer", "GET", "/api/v1/monitors", nil, []auth{func(r *http.Request) { r.Header.Set("Authorization", "Basic eDp5") }}, 401},
		{"bad cookie", "GET", "/api/v1/monitors", nil, []auth{session(&http.Cookie{Name: sessionCookie, Value: "forged"})}, 401},
		{"read key reads", "GET", "/api/v1/monitors", nil, []auth{bearer(readKey)}, 200},
		{"read key cannot write", "POST", "/api/v1/monitors", monitor, []auth{bearer(readKey)}, 403},
		{"read key cannot see webhooks", "GET", "/api/v1/webhooks", nil, []auth{bearer(readKey)}, 403},
		{"full key writes", "POST", "/api/v1/monitors", monitor, []auth{bearer(fullKey)}, 201},
		{"keys cannot manage keys", "GET", "/api/v1/api-keys", nil, []auth{bearer(fullKey)}, 403},
		{"session manages keys", "GET", "/api/v1/api-keys", nil, []auth{session(cookie)}, 200},
		{"health is public", "GET", "/healthz", nil, nil, 200},
	}
	for _, c := range cases {
		if rec := a.do(c.method, c.path, c.body, c.auth...); rec.Code != c.code {
			t.Errorf("%s: %d, want %d (%s)", c.name, rec.Code, c.code, rec.Body.String())
		}
	}
}

func TestAPIKeyLifecycle(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()

	created := expect[apiKeyJSON](t, a.do("POST", "/api/v1/api-keys", map[string]any{"name": " grafana "}, session(cookie)), 201)
	if !strings.HasPrefix(created.Key, "wu_"+created.Prefix+"_") || !created.ReadOnly || created.Name != "grafana" {
		t.Fatalf("created = %+v, want a wu_<prefix>_ key, read-only by default, trimmed name", created)
	}

	if rec := a.do("GET", "/api/v1/summary", nil, bearer(created.Key)); rec.Code != 200 {
		t.Fatalf("new key: %d", rec.Code)
	}

	keys := expect[[]apiKeyJSON](t, a.do("GET", "/api/v1/api-keys", nil, session(cookie)), 200)
	if len(keys) != 1 || keys[0].Key != "" || keys[0].LastUsedAt == nil {
		t.Fatalf("list = %+v, want one key without the secret and with last_used_at", keys)
	}

	if rec := a.do("POST", "/api/v1/api-keys", map[string]any{"name": ""}, session(cookie)); rec.Code != 400 {
		t.Fatalf("empty name: %d, want 400", rec.Code)
	}

	path := "/api/v1/api-keys/" + itoa(created.ID)
	if rec := a.do("DELETE", path, nil, session(cookie)); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := a.do("DELETE", path, nil, session(cookie)); rec.Code != 404 {
		t.Fatalf("delete again: %d, want 404", rec.Code)
	}
	if rec := a.do("GET", "/api/v1/summary", nil, bearer(created.Key)); rec.Code != 401 {
		t.Fatalf("revoked key: %d, want 401", rec.Code)
	}
}

func TestRequestBodyRules(t *testing.T) {
	a := newTestAPI(t)
	cookie := a.setup()

	rec := a.do("POST", "/api/v1/monitors", map[string]any{"name": "x", "nmae": "typo"}, session(cookie))
	if rec.Code != 400 || !strings.Contains(errorOf(t, rec), "nmae") {
		t.Errorf("unknown field: %d %s, want 400 naming the field", rec.Code, rec.Body.String())
	}

	req := a.do("POST", "/api/v1/monitors", nil, session(cookie), func(r *http.Request) {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	})
	if req.Code != http.StatusUnsupportedMediaType {
		t.Errorf("form body: %d, want 415", req.Code)
	}
}
