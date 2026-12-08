package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrSetupDone = errors.New("setup is already done")

type User struct {
	ID           int64
	Username     string
	PasswordHash string
}

func scanUser(row scanner) (User, error) {
	var user User
	err := row.Scan(&user.ID, &user.Username, &user.PasswordHash)
	return user, err
}

func (database *DB) HasUser(ctx context.Context) (bool, error) {
	var exists bool
	if err := database.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM user)`).Scan(&exists); err != nil {
		return false, fmt.Errorf("check for user: %w", err)
	}
	return exists, nil
}

// CreateFirstUser checks and inserts in one statement, so two setup
// requests at the same time cannot both create a user.
func (database *DB) CreateFirstUser(ctx context.Context, username, passwordHash string) (User, error) {
	err := database.execOne(ctx, `
		INSERT INTO user (username, password_hash, created_at)
		SELECT ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM user)`,
		username, passwordHash, now().Unix())
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrSetupDone
	}
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return database.UserByName(ctx, username)
}

func (database *DB) UserByName(ctx context.Context, username string) (User, error) {
	user, err := queryRow(ctx, database, scanUser, `SELECT id, username, password_hash FROM user WHERE username = ?`, username)
	if err != nil {
		return User{}, fmt.Errorf("get user: %w", err)
	}
	return user, nil
}

func (database *DB) CreateSession(ctx context.Context, tokenHash string, userID int64, expires time.Time) error {
	if _, err := database.ExecContext(ctx, `DELETE FROM session WHERE expires_at <= ?`, now().Unix()); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	_, err := database.ExecContext(ctx, `INSERT INTO session (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expires.Unix())
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (database *DB) SessionUser(ctx context.Context, tokenHash string) (User, error) {
	user, err := queryRow(ctx, database, scanUser, `
		SELECT user.id, user.username, user.password_hash
		FROM session JOIN user ON user.id = session.user_id
		WHERE session.token_hash = ? AND session.expires_at > ?`, tokenHash, now().Unix())
	if err != nil {
		return User{}, fmt.Errorf("get session: %w", err)
	}
	return user, nil
}

func (database *DB) DeleteSession(ctx context.Context, tokenHash string) error {
	if _, err := database.ExecContext(ctx, `DELETE FROM session WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// ResetPassword also deletes every session, so whoever holds an old login
// cookie is logged out with the old password.
func (database *DB) ResetPassword(ctx context.Context, passwordHash string) (username string, err error) {
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("reset password: %w", err)
	}
	defer tx.Rollback()

	err = tx.QueryRowContext(ctx, `UPDATE user SET password_hash = ? RETURNING username`, passwordHash).Scan(&username)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("reset password: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM session`); err != nil {
		return "", fmt.Errorf("reset password: delete sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("reset password: %w", err)
	}
	return username, nil
}
