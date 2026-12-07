package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/cwebb612/we-up/internal/db"
)

// access is what a route needs from the caller.
type access int

const (
	public      access = iota // no login
	readAccess                // a session or any API key
	writeAccess               // a session or a full-access API key
	sessionOnly               // a web UI session; API keys are refused
)

const (
	sessionCookie   = "weup_session"
	sessionLifetime = 30 * 24 * time.Hour
)

// caller is who made a request: a logged-in user, or an API key.
type caller struct {
	username string     // set for a session
	key      *db.APIKey // set for an API key
}

// require wraps h so it only runs for callers with the given access.
func (s *server) require(need access, h http.HandlerFunc) http.HandlerFunc {
	if need == public {
		return h
	}
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := s.identify(r)
		if err != nil {
			if errors.Is(err, errUnauthenticated) {
				writeError(w, http.StatusUnauthorized, err.Error())
			} else {
				s.serverError(w, r, err)
			}
			return
		}
		switch {
		case c.key != nil && need == sessionOnly:
			writeError(w, http.StatusForbidden, "API keys cannot do this; use the web UI")
			return
		case c.key != nil && c.key.ReadOnly && need == writeAccess:
			writeError(w, http.StatusForbidden, "this API key is read-only")
			return
		}
		h(w, r)
	}
}

var errUnauthenticated = errors.New("authentication required: log in or send Authorization: Bearer <api key>")

// identify finds the caller from the Authorization header (API key) or the
// session cookie. It returns errUnauthenticated if neither is valid.
func (s *server) identify(r *http.Request) (caller, error) {
	if header := r.Header.Get("Authorization"); header != "" {
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok {
			return caller{}, errUnauthenticated
		}
		key, err := s.checkAPIKey(r.Context(), token)
		if err != nil {
			return caller{}, err
		}
		return caller{key: &key}, nil
	}

	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return caller{}, errUnauthenticated
	}
	user, err := s.db.SessionUser(r.Context(), hashToken(cookie.Value))
	if errors.Is(err, db.ErrNotFound) {
		return caller{}, errUnauthenticated
	}
	if err != nil {
		return caller{}, err
	}
	return caller{username: user.Username}, nil
}

// checkAPIKey validates a full key ("wu_<prefix>_<secret>") and records
// that it was used.
func (s *server) checkAPIKey(ctx context.Context, token string) (db.APIKey, error) {
	prefix, ok := apiKeyPrefix(token)
	if !ok {
		return db.APIKey{}, errUnauthenticated
	}
	key, err := s.db.APIKeyByPrefix(ctx, prefix)
	if errors.Is(err, db.ErrNotFound) {
		return db.APIKey{}, errUnauthenticated
	}
	if err != nil {
		return db.APIKey{}, err
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(key.KeyHash)) != 1 {
		return db.APIKey{}, errUnauthenticated
	}
	if err := s.db.TouchAPIKey(ctx, key.ID); err != nil {
		s.log.Warn("record api key use", "err", err) // not worth failing the request
	}
	return key, nil
}

// API keys look like wu_<8 hex chars>_<43 base64url chars>. The prefix is
// public (shown in the UI, used for lookup); only a hash of the whole key
// is stored.
const (
	apiKeyStart     = "wu_"
	apiKeyPrefixLen = 8
)

func newAPIKey() (key, prefix string) {
	prefix = hex.EncodeToString(randomBytes(apiKeyPrefixLen / 2))
	return apiKeyStart + prefix + "_" + base64.RawURLEncoding.EncodeToString(randomBytes(32)), prefix
}

func apiKeyPrefix(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, apiKeyStart)
	if !ok || len(rest) < apiKeyPrefixLen+2 || rest[apiKeyPrefixLen] != '_' {
		return "", false
	}
	return rest[:apiKeyPrefixLen], true
}

// hashToken is used for session cookies and API keys. Both are long random
// values, so a fast hash is safe (bcrypt is only needed for passwords).
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b) // crypto/rand.Read never fails on supported platforms
	return b
}

// --- Handlers ---

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// authStatus tells the web UI which screen to show.
func (s *server) authStatus(w http.ResponseWriter, r *http.Request) {
	hasUser, err := s.db.HasUser(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	resp := map[string]any{"setup_required": !hasUser, "logged_in": false}
	if c, err := s.identify(r); err == nil && c.key == nil {
		resp["logged_in"] = true
		resp["username"] = c.username
	}
	writeData(w, http.StatusOK, resp)
}

// setup creates the admin account and logs it in. It works only once.
func (s *server) setup(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !readJSON(w, r, &in) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	switch {
	case in.Username == "" || utf8.RuneCountInString(in.Username) > 64:
		writeError(w, http.StatusBadRequest, "username: must be 1 to 64 characters")
		return
	case utf8.RuneCountInString(in.Password) < 8:
		writeError(w, http.StatusBadRequest, "password: must be at least 8 characters")
		return
	case len(in.Password) > 72: // bcrypt's limit
		writeError(w, http.StatusBadRequest, "password: must be at most 72 bytes")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcryptCost)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	user, err := s.db.CreateFirstUser(r.Context(), in.Username, string(hash))
	if errors.Is(err, db.ErrSetupDone) {
		writeError(w, http.StatusConflict, "setup is already done; log in instead")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if err := s.startSession(w, r, user.ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, map[string]string{"username": user.Username})
}

// bcryptCost is the work factor for password hashes. Tests lower it.
var bcryptCost = bcrypt.DefaultCost

// dummyHash is compared when the username is wrong, so a wrong username
// takes as long as a wrong password.
var dummyHash = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte("we-up dummy password"), bcryptCost)
	return h
})

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !readJSON(w, r, &in) {
		return
	}
	ip := clientIP(r)
	if !s.logins.allow(ip) {
		writeError(w, http.StatusTooManyRequests, "too many failed logins; wait a minute and try again")
		return
	}

	user, err := s.db.UserByName(r.Context(), strings.TrimSpace(in.Username))
	hash := []byte(user.PasswordHash)
	if errors.Is(err, db.ErrNotFound) {
		hash = dummyHash()
	} else if err != nil {
		s.serverError(w, r, err)
		return
	}
	// user.ID == 0 means the username was wrong: the dummy comparison only
	// spends the same time, it can never log anyone in.
	if bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) != nil || user.ID == 0 {
		s.logins.fail(ip)
		writeError(w, http.StatusUnauthorized, "wrong username or password")
		return
	}

	if err := s.startSession(w, r, user.ID); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, map[string]string{"username": user.Username})
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := s.db.DeleteSession(r.Context(), hashToken(cookie.Value)); err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	http.SetCookie(w, sessionCookieFor(r, "", -1))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) startSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token := base64.RawURLEncoding.EncodeToString(randomBytes(32))
	if err := s.db.CreateSession(r.Context(), hashToken(token), userID, time.Now().Add(sessionLifetime)); err != nil {
		return err
	}
	http.SetCookie(w, sessionCookieFor(r, token, int(sessionLifetime/time.Second)))
	return nil
}

// sessionCookieFor builds the session cookie. maxAge < 0 deletes it.
// SameSite=Strict means the browser never sends it with a request that
// another site started.
func sessionCookieFor(r *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		// Secure when the browser used HTTPS, directly or via a reverse proxy.
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	}
}

// clientIP is the address of the TCP peer. Behind a reverse proxy this is
// the proxy, so the login limit then applies to all clients together.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// loginLimiter allows 5 failed logins per IP per minute.
type loginLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

const (
	maxFailedLogins = 5
	loginWindow     = time.Minute
)

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: make(map[string][]time.Time)}
}

func (l *loginLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-loginWindow)
	recent := l.failures[ip][:0]
	for _, t := range l.failures[ip] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	if len(recent) == 0 {
		delete(l.failures, ip)
	} else {
		l.failures[ip] = recent
	}
	return len(recent) < maxFailedLogins
}

func (l *loginLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.failures) > 10_000 { // many addresses: start over rather than grow
		clear(l.failures)
	}
	l.failures[ip] = append(l.failures[ip], time.Now())
}
