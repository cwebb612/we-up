package api

import (
	"net/http"
	"time"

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
	setTrimmed(&wh.Name, in.Name)
	setTrimmed(&wh.URL, in.URL)
	set(&wh.Secret, in.Secret)
	set(&wh.Active, in.Active)
}

func validateWebhook(wh db.Webhook) string {
	if msg := validName(wh.Name); msg != "" {
		return msg
	}
	if !isHTTPURL(wh.URL) {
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
	writeData(w, http.StatusOK, mapSlice(hooks, toWebhookJSON))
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
	wh, ok := s.loadWebhook(w, r)
	if !ok {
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
		s.dbError(w, r, err, "webhook", wh.ID)
		return
	}
	writeData(w, http.StatusOK, toWebhookJSON(wh))
}

func (s *server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.db.DeleteWebhook(r.Context(), id); err != nil {
		s.dbError(w, r, err, "webhook", id)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// testWebhook sends one test alert now and reports the result. A failure
// is 502 with the reason, for example "webhook answered 404 Not Found".
func (s *server) testWebhook(w http.ResponseWriter, r *http.Request) {
	wh, ok := s.loadWebhook(w, r)
	if !ok {
		return
	}
	if err := s.alerts.Test(r.Context(), wh); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// loadWebhook reads the webhook named by {id}. On failure it writes the
// error response and returns false.
func (s *server) loadWebhook(w http.ResponseWriter, r *http.Request) (db.Webhook, bool) {
	id, ok := pathID(w, r)
	if !ok {
		return db.Webhook{}, false
	}
	wh, err := s.db.GetWebhook(r.Context(), id)
	if err != nil {
		s.dbError(w, r, err, "webhook", id)
		return db.Webhook{}, false
	}
	return wh, true
}
