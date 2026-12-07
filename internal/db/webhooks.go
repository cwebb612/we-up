package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Webhook is a URL that receives a JSON POST for every alert.
type Webhook struct {
	ID        int64
	Name      string
	URL       string
	Secret    string // optional HMAC-SHA256 key; "" means no signature
	Active    bool
	CreatedAt time.Time
}

const webhookColumns = `id, name, url, secret, active, created_at`

func scanWebhook(row scanner) (Webhook, error) {
	var (
		w       Webhook
		secret  sql.NullString
		created int64
	)
	if err := row.Scan(&w.ID, &w.Name, &w.URL, &secret, &w.Active, &created); err != nil {
		return Webhook{}, err
	}
	w.Secret = secret.String
	w.CreatedAt = fromUnix(created)
	return w, nil
}

// CreateWebhook stores w and returns it with ID and CreatedAt set.
func (d *DB) CreateWebhook(ctx context.Context, w Webhook) (Webhook, error) {
	w.CreatedAt = now()
	id, err := d.insert(ctx, `INSERT INTO webhook (name, url, secret, active, created_at) VALUES (?, ?, ?, ?, ?)`,
		w.Name, w.URL, nullString(w.Secret), w.Active, w.CreatedAt.Unix())
	if err != nil {
		return Webhook{}, fmt.Errorf("create webhook: %w", err)
	}
	w.ID = id
	return w, nil
}

// GetWebhook returns the webhook with the given ID, or ErrNotFound.
func (d *DB) GetWebhook(ctx context.Context, id int64) (Webhook, error) {
	w, err := queryRow(ctx, d, scanWebhook, `SELECT `+webhookColumns+` FROM webhook WHERE id = ?`, id)
	if err != nil {
		return Webhook{}, fmt.Errorf("get webhook %d: %w", id, err)
	}
	return w, nil
}

// ListWebhooks returns every webhook, ordered by ID.
func (d *DB) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	hooks, err := queryRows(ctx, d, scanWebhook, `SELECT `+webhookColumns+` FROM webhook ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list webhooks: %w", err)
	}
	return hooks, nil
}

// UpdateWebhook saves name, URL, secret, and active. It returns ErrNotFound
// if the webhook does not exist.
func (d *DB) UpdateWebhook(ctx context.Context, w Webhook) error {
	err := d.execOne(ctx, `UPDATE webhook SET name = ?, url = ?, secret = ?, active = ? WHERE id = ?`,
		w.Name, w.URL, nullString(w.Secret), w.Active, w.ID)
	if err != nil {
		return fmt.Errorf("update webhook %d: %w", w.ID, err)
	}
	return nil
}

// DeleteWebhook deletes a webhook. It returns ErrNotFound if there was none.
func (d *DB) DeleteWebhook(ctx context.Context, id int64) error {
	if err := d.execOne(ctx, `DELETE FROM webhook WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete webhook %d: %w", id, err)
	}
	return nil
}
