package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrNotFound = errors.New("not found")

type scanner interface {
	Scan(dest ...any) error
}

func queryRow[T any](ctx context.Context, database *DB, scan func(scanner) (T, error), query string, args ...any) (T, error) {
	value, err := scan(database.QueryRowContext(ctx, query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return value, ErrNotFound
	}
	return value, err
}

func queryRows[T any](ctx context.Context, database *DB, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []T
	for rows.Next() {
		value, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func (database *DB) insert(ctx context.Context, query string, args ...any) (int64, error) {
	res, err := database.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (database *DB) execOne(ctx context.Context, query string, args ...any) error {
	res, err := database.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	if count, err := res.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return ErrNotFound
	}
	return nil
}

func now() time.Time {
	return time.Now().UTC().Truncate(time.Second)
}

func nullString(text string) sql.NullString {
	return sql.NullString{String: text, Valid: text != ""}
}

func nullInt(value int) sql.NullInt64 {
	return sql.NullInt64{Int64: int64(value), Valid: value != 0}
}

func fromUnix(value int64) time.Time {
	return time.Unix(value, 0).UTC()
}

func fromUnixNull(value sql.NullInt64) *time.Time {
	if !value.Valid {
		return nil
	}
	return new(fromUnix(value.Int64))
}
