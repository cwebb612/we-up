package db

import (
	"context"
	"database/sql"
	"errors"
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

func scanWebhook(row interface{ Scan(...any) error }) (Webhook, error) {
	var (
		w       Webhook
		secret  sql.NullString
		created int64
	)
	if err := row.Scan(&w.ID, &w.Name, &w.URL, &secret, &w.Active, &created); err != nil {
		return Webhook{}, err
	}
	w.Secret = secret.String
	w.CreatedAt = time.Unix(created, 0).UTC()
	return w, nil
}

// CreateWebhook stores w and returns it with ID and CreatedAt set.
func (d *DB) CreateWebhook(ctx context.Context, w Webhook) (Webhook, error) {
	w.CreatedAt = time.Now().UTC().Truncate(time.Second)
	res, err := d.ExecContext(ctx, `INSERT INTO webhook (name, url, secret, active, created_at) VALUES (?, ?, ?, ?, ?)`,
		w.Name, w.URL, nullString(w.Secret), w.Active, w.CreatedAt.Unix())
	if err != nil {
		return Webhook{}, fmt.Errorf("create webhook: %w", err)
	}
	if w.ID, err = res.LastInsertId(); err != nil {
		return Webhook{}, fmt.Errorf("create webhook: %w", err)
	}
	return w, nil
}

// GetWebhook returns the webhook with the given ID, or ErrNotFound.
func (d *DB) GetWebhook(ctx context.Context, id int64) (Webhook, error) {
	w, err := scanWebhook(d.QueryRowContext(ctx, `SELECT `+webhookColumns+` FROM webhook WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Webhook{}, ErrNotFound
	}
	if err != nil {
		return Webhook{}, fmt.Errorf("get webhook: %w", err)
	}
	return w, nil
}

// ListWebhooks returns every webhook, ordered by ID.
func (d *DB) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+webhookColumns+` FROM webhook ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list webhooks: %w", err)
	}
	defer rows.Close()
	var out []Webhook
	for rows.Next() {
		w, err := scanWebhook(rows)
		if err != nil {
			return nil, fmt.Errorf("list webhooks: %w", err)
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// UpdateWebhook saves name, URL, secret, and active, and returns ErrNotFound
// if the webhook does not exist.
func (d *DB) UpdateWebhook(ctx context.Context, w Webhook) error {
	res, err := d.ExecContext(ctx, `UPDATE webhook SET name = ?, url = ?, secret = ?, active = ? WHERE id = ?`,
		w.Name, w.URL, nullString(w.Secret), w.Active, w.ID)
	if err != nil {
		return fmt.Errorf("update webhook: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteWebhook deletes a webhook. It returns ErrNotFound if there was none.
func (d *DB) DeleteWebhook(ctx context.Context, id int64) error {
	return deleteByID(ctx, d, "webhook", id)
}
