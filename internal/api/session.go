package api

import (
	"encoding/base64"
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

// Login for the web UI: one-time setup, login, logout, and the session cookie.

const (
	sessionCookie   = "weup_session"
	sessionLifetime = 30 * 24 * time.Hour
)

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
	s.startSession(w, r, http.StatusCreated, user)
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

	s.startSession(w, r, http.StatusOK, user)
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

// startSession logs user in: it stores a new session, sets the cookie, and
// answers with the username.
func (s *server) startSession(w http.ResponseWriter, r *http.Request, status int, user db.User) {
	token := base64.RawURLEncoding.EncodeToString(randomBytes(32))
	if err := s.db.CreateSession(r.Context(), hashToken(token), user.ID, time.Now().Add(sessionLifetime)); err != nil {
		s.serverError(w, r, err)
		return
	}
	http.SetCookie(w, sessionCookieFor(r, token, int(sessionLifetime/time.Second)))
	writeData(w, status, map[string]string{"username": user.Username})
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
