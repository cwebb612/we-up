package api

import (
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

type apiKeyJSON struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	ReadOnly   bool       `json:"read_only"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	Key        string     `json:"key,omitempty"` // only in the response that creates the key
}

func toAPIKeyJSON(k db.APIKey) apiKeyJSON {
	return apiKeyJSON{ID: k.ID, Name: k.Name, Prefix: k.Prefix, ReadOnly: k.ReadOnly,
		CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt}
}

func (s *server) listAPIKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.db.ListAPIKeys(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, mapSlice(keys, toAPIKeyJSON))
}

// createAPIKey makes a new key. The full key is in this response only.
func (s *server) createAPIKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		ReadOnly *bool  `json:"read_only"` // default true: give scripts the least access
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if msg := validName(in.Name); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	full, prefix := newAPIKey()
	key, err := s.db.CreateAPIKey(r.Context(), db.APIKey{
		Name:     in.Name,
		Prefix:   prefix,
		KeyHash:  hashToken(full),
		ReadOnly: in.ReadOnly == nil || *in.ReadOnly,
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := toAPIKeyJSON(key)
	out.Key = full
	writeData(w, http.StatusCreated, out)
}

func (s *server) deleteAPIKey(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteAPIKey(r.Context(), id); err != nil {
		s.dbError(w, r, err, "api key", id)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
