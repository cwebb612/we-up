package api

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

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
	out := make([]apiKeyJSON, 0, len(keys))
	for _, k := range keys {
		out = append(out, toAPIKeyJSON(k))
	}
	writeData(w, http.StatusOK, out)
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
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 100 {
		writeError(w, http.StatusBadRequest, "name: must be 1 to 100 characters")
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
	err := s.db.DeleteAPIKey(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "api key not found")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
