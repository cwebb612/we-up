package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type Webhook struct {
	ID        int64
	Name      string
	URL       string
	Secret    string
	Active    bool
	CreatedAt time.Time
}

const webhookColumns = `id, name, url, secret, active, created_at`

func scanWebhook(row scanner) (Webhook, error) {
	var (
		webhook Webhook
		secret  sql.NullString
		created int64
	)
	if err := row.Scan(&webhook.ID, &webhook.Name, &webhook.URL, &secret, &webhook.Active, &created); err != nil {
		return Webhook{}, err
	}
	webhook.Secret = secret.String
	webhook.CreatedAt = fromUnix(created)
	return webhook, nil
}

func (database *DB) CreateWebhook(ctx context.Context, webhook Webhook) (Webhook, error) {
	webhook.CreatedAt = now()
	id, err := database.insert(ctx, `INSERT INTO webhook (name, url, secret, active, created_at) VALUES (?, ?, ?, ?, ?)`,
		webhook.Name, webhook.URL, nullString(webhook.Secret), webhook.Active, webhook.CreatedAt.Unix())
	if err != nil {
		return Webhook{}, fmt.Errorf("create webhook: %w", err)
	}
	webhook.ID = id
	return webhook, nil
}

func (database *DB) GetWebhook(ctx context.Context, id int64) (Webhook, error) {
	webhook, err := queryRow(ctx, database, scanWebhook, `SELECT `+webhookColumns+` FROM webhook WHERE id = ?`, id)
	if err != nil {
		return Webhook{}, fmt.Errorf("get webhook %d: %w", id, err)
	}
	return webhook, nil
}

func (database *DB) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	hooks, err := queryRows(ctx, database, scanWebhook, `SELECT `+webhookColumns+` FROM webhook ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list webhooks: %w", err)
	}
	return hooks, nil
}

func (database *DB) UpdateWebhook(ctx context.Context, webhook Webhook) error {
	err := database.execOne(ctx, `UPDATE webhook SET name = ?, url = ?, secret = ?, active = ? WHERE id = ?`,
		webhook.Name, webhook.URL, nullString(webhook.Secret), webhook.Active, webhook.ID)
	if err != nil {
		return fmt.Errorf("update webhook %d: %w", webhook.ID, err)
	}
	return nil
}

func (database *DB) DeleteWebhook(ctx context.Context, id int64) error {
	if err := database.execOne(ctx, `DELETE FROM webhook WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete webhook %d: %w", id, err)
	}
	return nil
}
