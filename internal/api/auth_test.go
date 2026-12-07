package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestSetupLoginLogout(t *testing.T) {
	app := newTestAPI(t)

	authStatus := expect[map[string]any](t, app.do("GET", "/api/v1/auth/status", nil), 200)
	if authStatus["setup_required"] != true || authStatus["logged_in"] != false {
		t.Fatalf("status before setup = %v", authStatus)
	}

	cookie := app.setup()
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge <= 0 {
		t.Errorf("session cookie = %+v, want HttpOnly, SameSite=Strict, and a lifetime", cookie)
	}
	authStatus = expect[map[string]any](t, app.do("GET", "/api/v1/auth/status", nil, session(cookie)), 200)
	if authStatus["setup_required"] != false || authStatus["logged_in"] != true || authStatus["username"] != "admin" {
		t.Fatalf("status after setup = %v", authStatus)
	}

	if recorder := app.do("POST", "/api/v1/auth/setup", credentials{"other", "password123"}); recorder.Code != http.StatusConflict {
		t.Fatalf("second setup: %d, want 409", recorder.Code)
	}

	if recorder := app.do("POST", "/api/v1/auth/login", credentials{"admin", "wrong password"}); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d, want 401", recorder.Code)
	}
	if recorder := app.do("POST", "/api/v1/auth/login", credentials{"nobody", "correct horse"}); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("wrong username: %d, want 401", recorder.Code)
	}
	recorder := app.do("POST", "/api/v1/auth/login", credentials{" admin ", "correct horse"})
	expect[any](t, recorder, 200)
	second := sessionFrom(t, recorder)

	recorder = app.do("POST", "/api/v1/auth/logout", nil, session(second))
	if recorder.Code != http.StatusNoContent || recorder.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatalf("logout: %d, cookie %+v; want 204 and a deleted cookie", recorder.Code, recorder.Result().Cookies())
	}
	if recorder := app.do("GET", "/api/v1/monitors", nil, session(second)); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("after logout: %d, want 401", recorder.Code)
	}
	if recorder := app.do("GET", "/api/v1/monitors", nil, session(cookie)); recorder.Code != 200 {
		t.Fatalf("other session after logout: %d, want 200", recorder.Code)
	}
}

func TestSetupValidation(t *testing.T) {
	app := newTestAPI(t)
	cases := []struct {
		creds credentials
		want  string
	}{
		{credentials{"", "password123"}, "username"},
		{credentials{"admin", "short"}, "at least 8"},
		{credentials{"admin", strings.Repeat("x", 73)}, "at most 72"},
	}
	for _, test := range cases {
		recorder := app.do("POST", "/api/v1/auth/setup", test.creds)
		if recorder.Code != 400 || !strings.Contains(errorOf(t, recorder), test.want) {
			t.Errorf("%+v: %d %q, want 400 mentioning %q", test.creds, recorder.Code, recorder.Body.String(), test.want)
		}
	}
}

func TestLoginRateLimit(t *testing.T) {
	app := newTestAPI(t)
	app.setup()
	for range maxFailedLogins {
		app.do("POST", "/api/v1/auth/login", credentials{"admin", "guess"})
	}

	if recorder := app.do("POST", "/api/v1/auth/login", credentials{"admin", "correct horse"}); recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d failures: %d, want 429", maxFailedLogins, recorder.Code)
	}
}

func TestAccessLevels(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()
	readKey := app.newKey(cookie, true)
	fullKey := app.newKey(cookie, false)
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
		{"not bearer", "GET", "/api/v1/monitors", nil, []auth{func(request *http.Request) { request.Header.Set("Authorization", "Basic eDp5") }}, 401},
		{"bad cookie", "GET", "/api/v1/monitors", nil, []auth{session(&http.Cookie{Name: sessionCookie, Value: "forged"})}, 401},
		{"read key reads", "GET", "/api/v1/monitors", nil, []auth{bearer(readKey)}, 200},
		{"read key cannot write", "POST", "/api/v1/monitors", monitor, []auth{bearer(readKey)}, 403},
		{"read key cannot see webhooks", "GET", "/api/v1/webhooks", nil, []auth{bearer(readKey)}, 403},
		{"full key writes", "POST", "/api/v1/monitors", monitor, []auth{bearer(fullKey)}, 201},
		{"keys cannot manage keys", "GET", "/api/v1/api-keys", nil, []auth{bearer(fullKey)}, 403},
		{"session manages keys", "GET", "/api/v1/api-keys", nil, []auth{session(cookie)}, 200},
		{"health is public", "GET", "/healthz", nil, nil, 200},
	}
	for _, test := range cases {
		if recorder := app.do(test.method, test.path, test.body, test.auth...); recorder.Code != test.code {
			t.Errorf("%s: %d, want %d (%s)", test.name, recorder.Code, test.code, recorder.Body.String())
		}
	}
}

func TestAPIKeyLifecycle(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()

	created := expect[apiKeyJSON](t, app.do("POST", "/api/v1/api-keys", map[string]any{"name": " grafana "}, session(cookie)), 201)
	if !strings.HasPrefix(created.Key, "wu_"+created.Prefix+"_") || !created.ReadOnly || created.Name != "grafana" {
		t.Fatalf("created = %+v, want a wu_<prefix>_ key, read-only by default, trimmed name", created)
	}

	if recorder := app.do("GET", "/api/v1/summary", nil, bearer(created.Key)); recorder.Code != 200 {
		t.Fatalf("new key: %d", recorder.Code)
	}

	keys := expect[[]apiKeyJSON](t, app.do("GET", "/api/v1/api-keys", nil, session(cookie)), 200)
	if len(keys) != 1 || keys[0].Key != "" || keys[0].LastUsedAt == nil {
		t.Fatalf("list = %+v, want one key without the secret and with last_used_at", keys)
	}

	if recorder := app.do("POST", "/api/v1/api-keys", map[string]any{"name": ""}, session(cookie)); recorder.Code != 400 {
		t.Fatalf("empty name: %d, want 400", recorder.Code)
	}

	path := "/api/v1/api-keys/" + itoa(created.ID)
	if recorder := app.do("DELETE", path, nil, session(cookie)); recorder.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", recorder.Code)
	}
	if recorder := app.do("DELETE", path, nil, session(cookie)); recorder.Code != 404 {
		t.Fatalf("delete again: %d, want 404", recorder.Code)
	}
	if recorder := app.do("GET", "/api/v1/summary", nil, bearer(created.Key)); recorder.Code != 401 {
		t.Fatalf("revoked key: %d, want 401", recorder.Code)
	}
}

func TestRequestBodyRules(t *testing.T) {
	app := newTestAPI(t)
	cookie := app.setup()

	recorder := app.do("POST", "/api/v1/monitors", map[string]any{"name": "x", "nmae": "typo"}, session(cookie))
	if recorder.Code != 400 || !strings.Contains(errorOf(t, recorder), "nmae") {
		t.Errorf("unknown field: %d %s, want 400 naming the field", recorder.Code, recorder.Body.String())
	}

	request := app.do("POST", "/api/v1/monitors", nil, session(cookie), func(request *http.Request) {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	})
	if request.Code != http.StatusUnsupportedMediaType {
		t.Errorf("form body: %d, want 415", request.Code)
	}
}
