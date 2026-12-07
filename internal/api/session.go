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

const (
	sessionCookie   = "weup_session"
	sessionLifetime = 30 * 24 * time.Hour
)

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (api *server) authStatus(writer http.ResponseWriter, request *http.Request) {
	hasUser, err := api.db.HasUser(request.Context())
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	response := map[string]any{"setup_required": !hasUser, "logged_in": false}
	if who, err := api.identify(request); err == nil && who.key == nil {
		response["logged_in"] = true
		response["username"] = who.username
	}
	writeData(writer, http.StatusOK, response)
}

func (api *server) setup(writer http.ResponseWriter, request *http.Request) {
	var in credentials
	if !readJSON(writer, request, &in) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	switch {
	case in.Username == "" || utf8.RuneCountInString(in.Username) > 64:
		writeError(writer, http.StatusBadRequest, "username: must be 1 to 64 characters")
		return
	case utf8.RuneCountInString(in.Password) < 8:
		writeError(writer, http.StatusBadRequest, "password: must be at least 8 characters")
		return
	case len(in.Password) > 72:
		writeError(writer, http.StatusBadRequest, "password: must be at most 72 bytes")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcryptCost)
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	user, err := api.db.CreateFirstUser(request.Context(), in.Username, string(hash))
	if errors.Is(err, db.ErrSetupDone) {
		writeError(writer, http.StatusConflict, "setup is already done; log in instead")
		return
	}
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	api.startSession(writer, request, http.StatusCreated, user)
}

var bcryptCost = bcrypt.DefaultCost

// dummyHash is compared when the username is wrong, so a wrong username
// takes as long as a wrong password and does not reveal which usernames exist.
var dummyHash = sync.OnceValue(func() []byte {
	hash, _ := bcrypt.GenerateFromPassword([]byte("we-up dummy password"), bcryptCost)
	return hash
})

func (api *server) login(writer http.ResponseWriter, request *http.Request) {
	var in credentials
	if !readJSON(writer, request, &in) {
		return
	}
	ip := clientIP(request)
	if !api.logins.allow(ip) {
		writeError(writer, http.StatusTooManyRequests, "too many failed logins; wait a minute and try again")
		return
	}

	user, err := api.db.UserByName(request.Context(), strings.TrimSpace(in.Username))
	hash := []byte(user.PasswordHash)
	if errors.Is(err, db.ErrNotFound) {
		hash = dummyHash()
	} else if err != nil {
		api.serverError(writer, request, err)
		return
	}

	userExists := user.ID != 0
	if bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) != nil || !userExists {
		api.logins.fail(ip)
		writeError(writer, http.StatusUnauthorized, "wrong username or password")
		return
	}

	api.startSession(writer, request, http.StatusOK, user)
}

func (api *server) logout(writer http.ResponseWriter, request *http.Request) {
	if cookie, err := request.Cookie(sessionCookie); err == nil {
		if err := api.db.DeleteSession(request.Context(), hashToken(cookie.Value)); err != nil {
			api.serverError(writer, request, err)
			return
		}
	}
	http.SetCookie(writer, sessionCookieFor(request, "", -1))
	writer.WriteHeader(http.StatusNoContent)
}

func (api *server) startSession(writer http.ResponseWriter, request *http.Request, status int, user db.User) {
	token := base64.RawURLEncoding.EncodeToString(randomBytes(32))
	if err := api.db.CreateSession(request.Context(), hashToken(token), user.ID, time.Now().Add(sessionLifetime)); err != nil {
		api.serverError(writer, request, err)
		return
	}
	http.SetCookie(writer, sessionCookieFor(request, token, int(sessionLifetime/time.Second)))
	writeData(writer, status, map[string]string{"username": user.Username})
}

func sessionCookieFor(request *http.Request, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   request.TLS != nil || request.Header.Get("X-Forwarded-Proto") == "https",
	}
}

// clientIP is the TCP peer. Behind a reverse proxy that is the proxy, so the
// login limit then applies to all clients together.
func clientIP(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err != nil {
		return request.RemoteAddr
	}
	return host
}

type loginLimiter struct {
	mutex    sync.Mutex
	failures map[string][]time.Time
}

const (
	maxFailedLogins = 5
	loginWindow     = time.Minute
	maxTrackedIPs   = 10_000
)

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: make(map[string][]time.Time)}
}

func (limiter *loginLimiter) allow(ip string) bool {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	cutoff := time.Now().Add(-loginWindow)
	recent := limiter.failures[ip][:0]
	for _, failedAt := range limiter.failures[ip] {
		if failedAt.After(cutoff) {
			recent = append(recent, failedAt)
		}
	}
	if len(recent) == 0 {
		delete(limiter.failures, ip)
	} else {
		limiter.failures[ip] = recent
	}
	return len(recent) < maxFailedLogins
}

func (limiter *loginLimiter) fail(ip string) {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	if len(limiter.failures) > maxTrackedIPs {
		clear(limiter.failures)
	}
	limiter.failures[ip] = append(limiter.failures[ip], time.Now())
}
