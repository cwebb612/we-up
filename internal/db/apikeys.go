package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// APIKey is a key for scripts. Only a hash of the full key is stored.
type APIKey struct {
	ID         int64
	Name       string
	Prefix     string // public part of the key, shown in the UI and used for lookup
	KeyHash    string // SHA-256 of the full key
	ReadOnly   bool
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

const apiKeyColumns = `id, name, prefix, key_hash, read_only, created_at, last_used_at`

func scanAPIKey(row scanner) (APIKey, error) {
	var (
		k        APIKey
		created  int64
		lastUsed sql.NullInt64
	)
	if err := row.Scan(&k.ID, &k.Name, &k.Prefix, &k.KeyHash, &k.ReadOnly, &created, &lastUsed); err != nil {
		return APIKey{}, err
	}
	k.CreatedAt = fromUnix(created)
	k.LastUsedAt = fromUnixNull(lastUsed)
	return k, nil
}

// CreateAPIKey stores k and returns it with ID and CreatedAt set.
func (d *DB) CreateAPIKey(ctx context.Context, k APIKey) (APIKey, error) {
	k.CreatedAt = now()
	id, err := d.insert(ctx, `INSERT INTO api_key (name, prefix, key_hash, read_only, created_at) VALUES (?, ?, ?, ?, ?)`,
		k.Name, k.Prefix, k.KeyHash, k.ReadOnly, k.CreatedAt.Unix())
	if err != nil {
		return APIKey{}, fmt.Errorf("create api key: %w", err)
	}
	k.ID = id
	return k, nil
}

// ListAPIKeys returns every API key, newest first.
func (d *DB) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	keys, err := queryRows(ctx, d, scanAPIKey, `SELECT `+apiKeyColumns+` FROM api_key ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	return keys, nil
}

// APIKeyByPrefix returns the key with the given prefix, or ErrNotFound.
func (d *DB) APIKeyByPrefix(ctx context.Context, prefix string) (APIKey, error) {
	k, err := queryRow(ctx, d, scanAPIKey, `SELECT `+apiKeyColumns+` FROM api_key WHERE prefix = ?`, prefix)
	if err != nil {
		return APIKey{}, fmt.Errorf("get api key: %w", err)
	}
	return k, nil
}

// TouchAPIKey records that a key was used. To avoid a write on every
// request, it only writes when the stored time is more than a minute old.
func (d *DB) TouchAPIKey(ctx context.Context, id int64) error {
	t := now().Unix()
	_, err := d.ExecContext(ctx, `
		UPDATE api_key SET last_used_at = ?
		WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`, t, id, t-60)
	if err != nil {
		return fmt.Errorf("touch api key %d: %w", id, err)
	}
	return nil
}

// DeleteAPIKey revokes a key. It returns ErrNotFound if there was none.
func (d *DB) DeleteAPIKey(ctx context.Context, id int64) error {
	if err := d.execOne(ctx, `DELETE FROM api_key WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete api key %d: %w", id, err)
	}
	return nil
}
