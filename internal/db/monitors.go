package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Monitor types.
const (
	TypeHTTP = "http"
	TypeTCP  = "tcp"
	TypePing = "ping"
)

// Monitor is one thing We Up checks.
type Monitor struct {
	ID            int64
	Name          string
	Type          string // TypeHTTP, TypeTCP, or TypePing
	Target        string // URL (http), host:port (tcp), or host (ping)
	Interval      time.Duration
	Timeout       time.Duration
	Retries       int
	Keyword       string // http only; "" means no keyword check
	IgnoreTLS     bool   // http only
	Active        bool
	CertExpiresAt *time.Time // https only; nil until the first TLS check
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

const monitorColumns = `id, name, type, target, interval_s, timeout_s, retries,
	keyword, ignore_tls, active, cert_expires_at, created_at, updated_at`

func scanMonitor(row interface{ Scan(...any) error }) (Monitor, error) {
	var (
		m                    Monitor
		intervalS, timeoutS  int64
		keyword              sql.NullString
		certExpires          sql.NullInt64
		createdAt, updatedAt int64
	)
	err := row.Scan(&m.ID, &m.Name, &m.Type, &m.Target, &intervalS, &timeoutS, &m.Retries,
		&keyword, &m.IgnoreTLS, &m.Active, &certExpires, &createdAt, &updatedAt)
	if err != nil {
		return Monitor{}, err
	}
	m.Interval = time.Duration(intervalS) * time.Second
	m.Timeout = time.Duration(timeoutS) * time.Second
	m.Keyword = keyword.String
	m.CertExpiresAt = fromUnixNull(certExpires)
	m.CreatedAt = time.Unix(createdAt, 0).UTC()
	m.UpdatedAt = time.Unix(updatedAt, 0).UTC()
	return m, nil
}

// CreateMonitor inserts m and returns it with ID, CreatedAt, and UpdatedAt set.
// The schema's CHECK constraints reject invalid values.
func (d *DB) CreateMonitor(ctx context.Context, m Monitor) (Monitor, error) {
	now := time.Now().UTC().Truncate(time.Second)
	res, err := d.Write.ExecContext(ctx, `
		INSERT INTO monitor (name, type, target, interval_s, timeout_s, retries,
			keyword, ignore_tls, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.Name, m.Type, m.Target, int64(m.Interval/time.Second), int64(m.Timeout/time.Second), m.Retries,
		nullString(m.Keyword), m.IgnoreTLS, m.Active, now.Unix(), now.Unix())
	if err != nil {
		return Monitor{}, fmt.Errorf("create monitor: %w", err)
	}
	if m.ID, err = res.LastInsertId(); err != nil {
		return Monitor{}, fmt.Errorf("create monitor: %w", err)
	}
	m.CreatedAt, m.UpdatedAt = now, now
	return m, nil
}

// GetMonitor returns the monitor with the given ID, or sql.ErrNoRows.
func (d *DB) GetMonitor(ctx context.Context, id int64) (Monitor, error) {
	row := d.Read.QueryRowContext(ctx, `SELECT `+monitorColumns+` FROM monitor WHERE id = ?`, id)
	return scanMonitor(row)
}

// ListActiveMonitors returns every monitor with active = 1, ordered by ID.
func (d *DB) ListActiveMonitors(ctx context.Context) ([]Monitor, error) {
	rows, err := d.Read.QueryContext(ctx, `SELECT `+monitorColumns+` FROM monitor WHERE active = 1 ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list monitors: %w", err)
	}
	defer rows.Close()

	var out []Monitor
	for rows.Next() {
		m, err := scanMonitor(rows)
		if err != nil {
			return nil, fmt.Errorf("list monitors: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetCertExpiry stores the TLS certificate expiry date of an HTTPS monitor.
func (d *DB) SetCertExpiry(ctx context.Context, monitorID int64, expiresAt time.Time) error {
	_, err := d.Write.ExecContext(ctx,
		`UPDATE monitor SET cert_expires_at = ? WHERE id = ?`, expiresAt.Unix(), monitorID)
	if err != nil {
		return fmt.Errorf("set cert expiry: %w", err)
	}
	return nil
}

func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

func fromUnixNull(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}
