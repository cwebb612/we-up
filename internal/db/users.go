package db

import (
	"context"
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

func scanUser(row scanner) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash)
	return u, err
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
// user already exists. The check and the insert are one statement, so two
// setup requests at the same time cannot both succeed.
func (d *DB) CreateFirstUser(ctx context.Context, username, passwordHash string) (User, error) {
	err := d.execOne(ctx, `
		INSERT INTO user (username, password_hash, created_at)
		SELECT ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM user)`,
		username, passwordHash, now().Unix())
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrSetupDone
	}
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return d.UserByName(ctx, username)
}

// UserByName returns the user with the given username, or ErrNotFound.
func (d *DB) UserByName(ctx context.Context, username string) (User, error) {
	u, err := queryRow(ctx, d, scanUser, `SELECT id, username, password_hash FROM user WHERE username = ?`, username)
	if err != nil {
		return User{}, fmt.Errorf("get user: %w", err)
	}
	return u, nil
}

// Sessions: the cookie value is never stored, only its SHA-256 (tokenHash).

// CreateSession stores a login session. It also deletes expired sessions,
// so the table does not grow forever.
func (d *DB) CreateSession(ctx context.Context, tokenHash string, userID int64, expires time.Time) error {
	if _, err := d.ExecContext(ctx, `DELETE FROM session WHERE expires_at <= ?`, now().Unix()); err != nil {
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
	u, err := queryRow(ctx, d, scanUser, `
		SELECT user.id, user.username, user.password_hash
		FROM session JOIN user ON user.id = session.user_id
		WHERE session.token_hash = ? AND session.expires_at > ?`, tokenHash, now().Unix())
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
