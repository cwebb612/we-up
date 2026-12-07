package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrSetupDone is returned by CreateFirstUser when a user already exists.
var ErrSetupDone = errors.New("setup is already done")

// User is the admin account. We Up has exactly one.
type User struct {
	ID           int64
	Username     string
	PasswordHash string // bcrypt
}

// HasUser reports whether the admin account exists (setup is done).
func (d *DB) HasUser(ctx context.Context) (bool, error) {
	var exists bool
	if err := d.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user)`).Scan(&exists); err != nil {
		return false, fmt.Errorf("check for user: %w", err)
	}
	return exists, nil
}

// CreateFirstUser creates the admin account. It returns ErrSetupDone if a
// user already exists; the check and the insert are one statement, so two
// setup requests at the same time cannot both succeed.
func (d *DB) CreateFirstUser(ctx context.Context, username, passwordHash string) (User, error) {
	res, err := d.ExecContext(ctx, `
		INSERT INTO user (username, password_hash, created_at)
		SELECT ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM user)`,
		username, passwordHash, time.Now().Unix())
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return User{}, ErrSetupDone
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return User{ID: id, Username: username, PasswordHash: passwordHash}, nil
}

// UserByName returns the user with the given username, or ErrNotFound.
func (d *DB) UserByName(ctx context.Context, username string) (User, error) {
	var u User
	err := d.QueryRowContext(ctx, `SELECT id, username, password_hash FROM user WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user: %w", err)
	}
	return u, nil
}

// CreateSession stores a login session. tokenHash is the SHA-256 of the
// cookie value; the cookie value itself is never stored. It also deletes
// expired sessions, so the table does not grow forever.
func (d *DB) CreateSession(ctx context.Context, tokenHash string, userID int64, expires time.Time) error {
	if _, err := d.ExecContext(ctx, `DELETE FROM session WHERE expires_at <= ?`, time.Now().Unix()); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	_, err := d.ExecContext(ctx, `INSERT INTO session (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expires.Unix())
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// SessionUser returns the user of an unexpired session, or ErrNotFound.
func (d *DB) SessionUser(ctx context.Context, tokenHash string) (User, error) {
	var u User
	err := d.QueryRowContext(ctx, `
		SELECT user.id, user.username, user.password_hash
		FROM session JOIN user ON user.id = session.user_id
		WHERE session.token_hash = ? AND session.expires_at > ?`, tokenHash, time.Now().Unix()).
		Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get session: %w", err)
	}
	return u, nil
}

// DeleteSession logs a session out. Deleting a missing session is not an error.
func (d *DB) DeleteSession(ctx context.Context, tokenHash string) error {
	if _, err := d.ExecContext(ctx, `DELETE FROM session WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// APIKey is a key for scripts. Only a hash of the secret part is stored.
type APIKey struct {
	ID         int64
	Name       string
	Prefix     string // public part of the key, shown in the UI
	KeyHash    string // SHA-256 of the full key
	ReadOnly   bool
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

const apiKeyColumns = `id, name, prefix, key_hash, read_only, created_at, last_used_at`

func scanAPIKey(row interface{ Scan(...any) error }) (APIKey, error) {
	var (
		k        APIKey
		created  int64
		lastUsed sql.NullInt64
	)
	if err := row.Scan(&k.ID, &k.Name, &k.Prefix, &k.KeyHash, &k.ReadOnly, &created, &lastUsed); err != nil {
		return APIKey{}, err
	}
	k.CreatedAt = time.Unix(created, 0).UTC()
	k.LastUsedAt = fromUnixNull(lastUsed)
	return k, nil
}

// CreateAPIKey stores k and returns it with ID and CreatedAt set.
func (d *DB) CreateAPIKey(ctx context.Context, k APIKey) (APIKey, error) {
	k.CreatedAt = time.Now().UTC().Truncate(time.Second)
	res, err := d.ExecContext(ctx, `
		INSERT INTO api_key (name, prefix, key_hash, read_only, created_at) VALUES (?, ?, ?, ?, ?)`,
		k.Name, k.Prefix, k.KeyHash, k.ReadOnly, k.CreatedAt.Unix())
	if err != nil {
		return APIKey{}, fmt.Errorf("create api key: %w", err)
	}
	if k.ID, err = res.LastInsertId(); err != nil {
		return APIKey{}, fmt.Errorf("create api key: %w", err)
	}
	return k, nil
}

// ListAPIKeys returns every API key, newest first.
func (d *DB) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := d.QueryContext(ctx, `SELECT `+apiKeyColumns+` FROM api_key ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer rows.Close()
	var out []APIKey
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, fmt.Errorf("list api keys: %w", err)
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// APIKeyByPrefix returns the key with the given prefix, or ErrNotFound.
func (d *DB) APIKeyByPrefix(ctx context.Context, prefix string) (APIKey, error) {
	k, err := scanAPIKey(d.QueryRowContext(ctx, `SELECT `+apiKeyColumns+` FROM api_key WHERE prefix = ?`, prefix))
	if errors.Is(err, sql.ErrNoRows) {
		return APIKey{}, ErrNotFound
	}
	if err != nil {
		return APIKey{}, fmt.Errorf("get api key: %w", err)
	}
	return k, nil
}

// TouchAPIKey records that a key was used. To avoid a write on every
// request, it only writes when the stored time is more than a minute old.
func (d *DB) TouchAPIKey(ctx context.Context, id int64) error {
	now := time.Now().Unix()
	_, err := d.ExecContext(ctx, `
		UPDATE api_key SET last_used_at = ?
		WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`, now, id, now-60)
	if err != nil {
		return fmt.Errorf("touch api key: %w", err)
	}
	return nil
}

// DeleteAPIKey revokes a key. It returns ErrNotFound if there was none.
func (d *DB) DeleteAPIKey(ctx context.Context, id int64) error {
	return deleteByID(ctx, d, "api_key", id)
}
