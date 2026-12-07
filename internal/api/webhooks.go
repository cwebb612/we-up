package api

import (
	"net/http"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

type webhookJSON struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	HasSecret bool      `json:"has_secret"`
	Active    bool      `json:"active"`
	CreatedAt time.Time `json:"created_at"`
}

func toWebhookJSON(webhook db.Webhook) webhookJSON {
	return webhookJSON{ID: webhook.ID, Name: webhook.Name, URL: webhook.URL, HasSecret: webhook.Secret != "", Active: webhook.Active, CreatedAt: webhook.CreatedAt}
}

type webhookInput struct {
	Name   *string `json:"name"`
	URL    *string `json:"url"`
	Secret *string `json:"secret"`
	Active *bool   `json:"active"`
}

func (in webhookInput) applyTo(webhook *db.Webhook) {
	setTrimmed(&webhook.Name, in.Name)
	setTrimmed(&webhook.URL, in.URL)
	set(&webhook.Secret, in.Secret)
	set(&webhook.Active, in.Active)
}

func validateWebhook(webhook db.Webhook) string {
	if message := validName(webhook.Name); message != "" {
		return message
	}
	if !isHTTPURL(webhook.URL) {
		return "url: must be an http:// or https:// URL"
	}
	if len(webhook.Secret) > 256 {
		return "secret: must be at most 256 bytes"
	}
	return ""
}

func (api *server) listWebhooks(writer http.ResponseWriter, request *http.Request) {
	webhooks, err := api.db.ListWebhooks(request.Context())
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	writeData(writer, http.StatusOK, mapSlice(webhooks, toWebhookJSON))
}

func (api *server) createWebhook(writer http.ResponseWriter, request *http.Request) {
	var in webhookInput
	if !readJSON(writer, request, &in) {
		return
	}
	webhook := db.Webhook{Active: true}
	in.applyTo(&webhook)
	if message := validateWebhook(webhook); message != "" {
		writeError(writer, http.StatusBadRequest, message)
		return
	}
	webhook, err := api.db.CreateWebhook(request.Context(), webhook)
	if err != nil {
		api.serverError(writer, request, err)
		return
	}
	writeData(writer, http.StatusCreated, toWebhookJSON(webhook))
}

func (api *server) updateWebhook(writer http.ResponseWriter, request *http.Request) {
	webhook, ok := api.loadWebhook(writer, request)
	if !ok {
		return
	}
	var in webhookInput
	if !readJSON(writer, request, &in) {
		return
	}
	in.applyTo(&webhook)
	if message := validateWebhook(webhook); message != "" {
		writeError(writer, http.StatusBadRequest, message)
		return
	}
	if err := api.db.UpdateWebhook(request.Context(), webhook); err != nil {
		api.dbError(writer, request, err, "webhook", webhook.ID)
		return
	}
	writeData(writer, http.StatusOK, toWebhookJSON(webhook))
}

func (api *server) deleteWebhook(writer http.ResponseWriter, request *http.Request) {
	id, ok := pathID(writer, request)
	if !ok {
		return
	}
	if err := api.db.DeleteWebhook(request.Context(), id); err != nil {
		api.dbError(writer, request, err, "webhook", id)
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (api *server) testWebhook(writer http.ResponseWriter, request *http.Request) {
	webhook, ok := api.loadWebhook(writer, request)
	if !ok {
		return
	}
	if err := api.alerts.Test(request.Context(), webhook); err != nil {
		writeError(writer, http.StatusBadGateway, err.Error())
		return
	}
	writer.WriteHeader(http.StatusNoContent)
}

func (api *server) loadWebhook(writer http.ResponseWriter, request *http.Request) (db.Webhook, bool) {
	id, ok := pathID(writer, request)
	if !ok {
		return db.Webhook{}, false
	}
	webhook, err := api.db.GetWebhook(request.Context(), id)
	if err != nil {
		api.dbError(writer, request, err, "webhook", id)
		return db.Webhook{}, false
	}
	return webhook, true
}
