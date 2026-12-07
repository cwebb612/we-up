package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cwebb612/we-up/internal/db"
)

// webhookJSON never contains the secret, only whether there is one.
type webhookJSON struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	HasSecret bool      `json:"has_secret"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
}

func toWebhookJSON(wh db.Webhook) webhookJSON {
	return webhookJSON{ID: wh.ID, Name: wh.Name, URL: wh.URL, HasSecret: wh.Secret != "", Active: wh.Active, CreatedAt: wh.CreatedAt}
}

// webhookInput is the body of POST and PATCH. A nil field is "not given".
// Send "secret": "" to remove a secret.
type webhookInput struct {
	Name   *string `json:"name"`
	URL    *string `json:"url"`
	Secret *string `json:"secret"`
	Active *bool   `json:"active"`
}

func (in webhookInput) applyTo(wh *db.Webhook) {
	set(&wh.Name, in.Name, strings.TrimSpace)
	set(&wh.URL, in.URL, strings.TrimSpace)
	set(&wh.Secret, in.Secret, nil)
	set(&wh.Active, in.Active, nil)
}

func validateWebhook(wh db.Webhook) string {
	if wh.Name == "" || utf8.RuneCountInString(wh.Name) > 100 {
		return "name: must be 1 to 100 characters"
	}
	if u, err := url.Parse(wh.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "url: must be an http:// or https:// URL"
	}
	if len(wh.Secret) > 256 {
		return "secret: must be at most 256 bytes"
	}
	return ""
}

func (s *server) listWebhooks(w http.ResponseWriter, r *http.Request) {
	hooks, err := s.db.ListWebhooks(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := make([]webhookJSON, 0, len(hooks))
	for _, wh := range hooks {
		out = append(out, toWebhookJSON(wh))
	}
	writeData(w, http.StatusOK, out)
}

func (s *server) createWebhook(w http.ResponseWriter, r *http.Request) {
	var in webhookInput
	if !readJSON(w, r, &in) {
		return
	}
	wh := db.Webhook{Active: true}
	in.applyTo(&wh)
	if msg := validateWebhook(wh); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	wh, err := s.db.CreateWebhook(r.Context(), wh)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, toWebhookJSON(wh))
}

func (s *server) updateWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	wh, err := s.db.GetWebhook(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("webhook %d not found", id))
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var in webhookInput
	if !readJSON(w, r, &in) {
		return
	}
	in.applyTo(&wh)
	if msg := validateWebhook(wh); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.db.UpdateWebhook(r.Context(), wh); err != nil {
		s.serverError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, toWebhookJSON(wh))
}

func (s *server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	err := s.db.DeleteWebhook(r.Context(), id)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("webhook %d not found", id))
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
