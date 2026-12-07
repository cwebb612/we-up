package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type APIKey struct {
	ID         int64
	Name       string
	Prefix     string
	KeyHash    string
	ReadOnly   bool
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

const apiKeyColumns = `id, name, prefix, key_hash, read_only, created_at, last_used_at`

func scanAPIKey(row scanner) (APIKey, error) {
	var (
		key      APIKey
		created  int64
		lastUsed sql.NullInt64
	)
	if err := row.Scan(&key.ID, &key.Name, &key.Prefix, &key.KeyHash, &key.ReadOnly, &created, &lastUsed); err != nil {
		return APIKey{}, err
	}
	key.CreatedAt = fromUnix(created)
	key.LastUsedAt = fromUnixNull(lastUsed)
	return key, nil
}

func (database *DB) CreateAPIKey(ctx context.Context, key APIKey) (APIKey, error) {
	key.CreatedAt = now()
	id, err := database.insert(ctx, `INSERT INTO api_key (name, prefix, key_hash, read_only, created_at) VALUES (?, ?, ?, ?, ?)`,
		key.Name, key.Prefix, key.KeyHash, key.ReadOnly, key.CreatedAt.Unix())
	if err != nil {
		return APIKey{}, fmt.Errorf("create api key: %w", err)
	}
	key.ID = id
	return key, nil
}

func (database *DB) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	keys, err := queryRows(ctx, database, scanAPIKey, `SELECT `+apiKeyColumns+` FROM api_key ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	return keys, nil
}

func (database *DB) APIKeyByPrefix(ctx context.Context, prefix string) (APIKey, error) {
	key, err := queryRow(ctx, database, scanAPIKey, `SELECT `+apiKeyColumns+` FROM api_key WHERE prefix = ?`, prefix)
	if err != nil {
		return APIKey{}, fmt.Errorf("get api key: %w", err)
	}
	return key, nil
}

const lastUsedPrecision = time.Minute

func (database *DB) TouchAPIKey(ctx context.Context, id int64) error {
	usedAt := now()
	_, err := database.ExecContext(ctx, `
		UPDATE api_key SET last_used_at = ?
		WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`,
		usedAt.Unix(), id, usedAt.Add(-lastUsedPrecision).Unix())
	if err != nil {
		return fmt.Errorf("touch api key %d: %w", id, err)
	}
	return nil
}

func (database *DB) DeleteAPIKey(ctx context.Context, id int64) error {
	if err := database.execOne(ctx, `DELETE FROM api_key WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete api key %d: %w", id, err)
	}
	return nil
}
