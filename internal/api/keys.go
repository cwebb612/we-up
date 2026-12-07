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
	Key        string     `json:"key,omitempty"`
}

func toAPIKeyJSON(key db.APIKey) apiKeyJSON {
	return apiKeyJSON{ID: key.ID, Name: key.Name, Prefix: key.Prefix, ReadOnly: key.ReadOnly,
		CreatedAt: key.CreatedAt, LastUsedAt: key.LastUsedAt}
}

func (api *server) listAPIKeys(writer http.ResponseWriter, request *http.Request) {
	keys, err := api.db.ListAPIKeys(request.Context())
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	writeData(writer, http.StatusOK, mapSlice(keys, toAPIKeyJSON))
}

func (api *server) createAPIKey(writer http.ResponseWriter, request *http.Request) {
	var in struct {
		Name     string `json:"name"`
		ReadOnly *bool  `json:"read_only"`
	}
	if !readJSON(writer, request, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if message := validName(in.Name); message != "" {
		writeError(writer, http.StatusBadRequest, message)
		return
	}

	fullKey, prefix := newAPIKey()
	key, err := api.db.CreateAPIKey(request.Context(), db.APIKey{
		Name:     in.Name,
		Prefix:   prefix,
		KeyHash:  hashToken(fullKey),
		ReadOnly: in.ReadOnly == nil || *in.ReadOnly,
	})
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	out := toAPIKeyJSON(key)
	out.Key = fullKey
	writeData(writer, http.StatusCreated, out)
}

func (api *server) deleteAPIKey(writer http.ResponseWriter, request *http.Request) {
	id, ok := pathID(writer, request)
	if !ok {
		return
	}
	if err := api.db.DeleteAPIKey(request.Context(), id); err != nil {
		api.dbError(writer, request, err, "api key", id)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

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
