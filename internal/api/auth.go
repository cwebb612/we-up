package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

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
