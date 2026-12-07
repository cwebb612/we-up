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

type access int

const (
	public access = iota
	readAccess
	writeAccess
	sessionOnly
)

type caller struct {
	username string
	key      *db.APIKey
}

func (api *server) require(need access, next http.HandlerFunc) http.HandlerFunc {
	if need == public {
		return next
	}
	return func(writer http.ResponseWriter, request *http.Request) {
		who, err := api.identify(request)
		if err != nil {
			if errors.Is(err, errUnauthenticated) {
				writeError(writer, http.StatusUnauthorized, err.Error())
			} else {
				api.serverError(writer, request, err)
			}
			return
		}
		switch {
		case who.key != nil && need == sessionOnly:
			writeError(writer, http.StatusForbidden, "API keys cannot do this; use the web UI")
			return
		case who.key != nil && who.key.ReadOnly && need == writeAccess:
			writeError(writer, http.StatusForbidden, "this API key is read-only")
			return
		}
		next(writer, request)
	}
}

var errUnauthenticated = errors.New("authentication required: log in or send Authorization: Bearer <api key>")

func (api *server) identify(request *http.Request) (caller, error) {
	if header := request.Header.Get("Authorization"); header != "" {
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok {
			return caller{}, errUnauthenticated
		}
		key, err := api.checkAPIKey(request.Context(), token)
		if err != nil {
			return caller{}, err
		}
		return caller{key: &key}, nil
	}

	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		return caller{}, errUnauthenticated
	}
	user, err := api.db.SessionUser(request.Context(), hashToken(cookie.Value))
	if errors.Is(err, db.ErrNotFound) {
		return caller{}, errUnauthenticated
	}
	if err != nil {
		return caller{}, err
	}
	return caller{username: user.Username}, nil
}

func (api *server) checkAPIKey(ctx context.Context, token string) (db.APIKey, error) {
	prefix, ok := apiKeyPrefix(token)
	if !ok {
		return db.APIKey{}, errUnauthenticated
	}
	key, err := api.db.APIKeyByPrefix(ctx, prefix)
	if errors.Is(err, db.ErrNotFound) {
		return db.APIKey{}, errUnauthenticated
	}
	if err != nil {
		return db.APIKey{}, err
	}
	if subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(key.KeyHash)) != 1 {
		return db.APIKey{}, errUnauthenticated
	}
	if err := api.db.TouchAPIKey(ctx, key.ID); err != nil {
		api.log.Warn("record api key use", "err", err)
	}
	return key, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomBytes(count int) []byte {
	random := make([]byte, count)
	_, _ = rand.Read(random)
	return random
}
