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
	// CertAlertDays is the last cert.expiring threshold (14, 7, or 1 days)
	// alerted for this certificate; 0 means none yet.
	CertAlertDays int
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

const monitorColumns = `id, name, type, target, interval_s, timeout_s, retries,
	keyword, ignore_tls, active, cert_expires_at, cert_alert_threshold, created_at, updated_at`

func scanMonitor(row scanner) (Monitor, error) {
	var (
		m                    Monitor
		intervalS, timeoutS  int64
		keyword              sql.NullString
		certExpires          sql.NullInt64
		certAlertDays        sql.NullInt64
		createdAt, updatedAt int64
	)
	err := row.Scan(&m.ID, &m.Name, &m.Type, &m.Target, &intervalS, &timeoutS, &m.Retries,
		&keyword, &m.IgnoreTLS, &m.Active, &certExpires, &certAlertDays, &createdAt, &updatedAt)
	if err != nil {
		return Monitor{}, err
	}
	m.Interval = time.Duration(intervalS) * time.Second
	m.Timeout = time.Duration(timeoutS) * time.Second
	m.Keyword = keyword.String
	m.CertExpiresAt = fromUnixNull(certExpires)
	m.CertAlertDays = int(certAlertDays.Int64)
	m.CreatedAt, m.UpdatedAt = fromUnix(createdAt), fromUnix(updatedAt)
	return m, nil
}

// CreateMonitor inserts m and returns it with ID, CreatedAt, and UpdatedAt set.
// The schema's CHECK constraints reject invalid values.
func (d *DB) CreateMonitor(ctx context.Context, m Monitor) (Monitor, error) {
	m.CreatedAt, m.UpdatedAt = now(), now()
	id, err := d.insert(ctx, `
		INSERT INTO monitor (name, type, target, interval_s, timeout_s, retries,
			keyword, ignore_tls, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.Name, m.Type, m.Target, seconds(m.Interval), seconds(m.Timeout), m.Retries,
		nullString(m.Keyword), m.IgnoreTLS, m.Active, m.CreatedAt.Unix(), m.UpdatedAt.Unix())
	if err != nil {
		return Monitor{}, fmt.Errorf("create monitor: %w", err)
	}
	m.ID = id
	return m, nil
}

// GetMonitor returns the monitor with the given ID, or ErrNotFound.
func (d *DB) GetMonitor(ctx context.Context, id int64) (Monitor, error) {
	m, err := queryRow(ctx, d, scanMonitor, `SELECT `+monitorColumns+` FROM monitor WHERE id = ?`, id)
	if err != nil {
		return Monitor{}, fmt.Errorf("get monitor %d: %w", id, err)
	}
	return m, nil
}

// ListMonitors returns every monitor, ordered by name.
func (d *DB) ListMonitors(ctx context.Context) ([]Monitor, error) {
	ms, err := queryRows(ctx, d, scanMonitor, `SELECT `+monitorColumns+` FROM monitor ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, fmt.Errorf("list monitors: %w", err)
	}
	return ms, nil
}

// ListActiveMonitors returns every monitor with active = 1, ordered by ID.
func (d *DB) ListActiveMonitors(ctx context.Context) ([]Monitor, error) {
	ms, err := queryRows(ctx, d, scanMonitor, `SELECT `+monitorColumns+` FROM monitor WHERE active = 1 ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list active monitors: %w", err)
	}
	return ms, nil
}

// UpdateMonitor saves the settings of m and returns the stored monitor, or
// ErrNotFound. It ignores m's certificate fields, because only the
// scheduler writes them (SetCert): an edit must not undo an alert that was
// just recorded. When the type or target changes, it clears them, because
// they belonged to the old target.
func (d *DB) UpdateMonitor(ctx context.Context, m Monitor) (Monitor, error) {
	// In an UPDATE, column names on the right of = are the old values.
	err := d.execOne(ctx, `
		UPDATE monitor SET
			cert_expires_at      = iif(type = ?1 AND target = ?2, cert_expires_at, NULL),
			cert_alert_threshold = iif(type = ?1 AND target = ?2, cert_alert_threshold, NULL),
			type = ?1, target = ?2, name = ?3, interval_s = ?4, timeout_s = ?5, retries = ?6,
			keyword = ?7, ignore_tls = ?8, active = ?9, updated_at = ?10
		WHERE id = ?11`,
		m.Type, m.Target, m.Name, seconds(m.Interval), seconds(m.Timeout), m.Retries,
		nullString(m.Keyword), m.IgnoreTLS, m.Active, now().Unix(), m.ID)
	if err != nil {
		return Monitor{}, fmt.Errorf("update monitor %d: %w", m.ID, err)
	}
	return d.GetMonitor(ctx, m.ID)
}

// SetCert stores an HTTPS monitor's certificate expiry date and the last
// expiry threshold alerted for it (0 for none).
func (d *DB) SetCert(ctx context.Context, monitorID int64, expiresAt time.Time, alertDays int) error {
	err := d.execOne(ctx, `UPDATE monitor SET cert_expires_at = ?, cert_alert_threshold = ? WHERE id = ?`,
		expiresAt.Unix(), nullInt(alertDays), monitorID)
	if err != nil {
		return fmt.Errorf("set certificate of monitor %d: %w", monitorID, err)
	}
	return nil
}

// DeleteMonitor deletes a monitor and (by ON DELETE CASCADE) its heartbeats.
// It returns ErrNotFound if there was none.
func (d *DB) DeleteMonitor(ctx context.Context, id int64) error {
	if err := d.execOne(ctx, `DELETE FROM monitor WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete monitor %d: %w", id, err)
	}
	return nil
}

func seconds(d time.Duration) int64 {
	return int64(d / time.Second)
}
