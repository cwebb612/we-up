package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const (
	TypeHTTP = "http"
	TypeTCP  = "tcp"
	TypePing = "ping"
)

type Monitor struct {
	ID                int64
	Name              string
	Type              string
	Target            string
	Interval          time.Duration
	Timeout           time.Duration
	Retries           int
	Keyword           string
	IgnoreTLS         bool
	Active            bool
	CertExpiresAt     *time.Time
	CertLastAlertDays int
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

const monitorColumns = `id, name, type, target, interval_s, timeout_s, retries,
	keyword, ignore_tls, active, cert_expires_at, cert_alert_threshold, created_at, updated_at`

func scanMonitor(row scanner) (Monitor, error) {
	var (
		monitor              Monitor
		intervalS, timeoutS  int64
		keyword              sql.NullString
		certExpires          sql.NullInt64
		certAlertDays        sql.NullInt64
		createdAt, updatedAt int64
	)
	err := row.Scan(&monitor.ID, &monitor.Name, &monitor.Type, &monitor.Target, &intervalS, &timeoutS, &monitor.Retries,
		&keyword, &monitor.IgnoreTLS, &monitor.Active, &certExpires, &certAlertDays, &createdAt, &updatedAt)
	if err != nil {
		return Monitor{}, err
	}
	monitor.Interval = time.Duration(intervalS) * time.Second
	monitor.Timeout = time.Duration(timeoutS) * time.Second
	monitor.Keyword = keyword.String
	monitor.CertExpiresAt = fromUnixNull(certExpires)
	monitor.CertLastAlertDays = int(certAlertDays.Int64)
	monitor.CreatedAt, monitor.UpdatedAt = fromUnix(createdAt), fromUnix(updatedAt)
	return monitor, nil
}

func (database *DB) CreateMonitor(ctx context.Context, monitor Monitor) (Monitor, error) {
	monitor.CreatedAt, monitor.UpdatedAt = now(), now()
	id, err := database.insert(ctx, `
		INSERT INTO monitor (name, type, target, interval_s, timeout_s, retries,
			keyword, ignore_tls, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		monitor.Name, monitor.Type, monitor.Target, seconds(monitor.Interval), seconds(monitor.Timeout), monitor.Retries,
		nullString(monitor.Keyword), monitor.IgnoreTLS, monitor.Active, monitor.CreatedAt.Unix(), monitor.UpdatedAt.Unix())
	if err != nil {
		return Monitor{}, fmt.Errorf("create monitor: %w", err)
	}
	monitor.ID = id
	return monitor, nil
}

func (database *DB) GetMonitor(ctx context.Context, id int64) (Monitor, error) {
	monitor, err := queryRow(ctx, database, scanMonitor, `SELECT `+monitorColumns+` FROM monitor WHERE id = ?`, id)
	if err != nil {
		return Monitor{}, fmt.Errorf("get monitor %d: %w", id, err)
	}
	return monitor, nil
}

func (database *DB) ListMonitors(ctx context.Context) ([]Monitor, error) {
	monitors, err := queryRows(ctx, database, scanMonitor, `SELECT `+monitorColumns+` FROM monitor ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, fmt.Errorf("list monitors: %w", err)
	}
	return monitors, nil
}

func (database *DB) ListActiveMonitors(ctx context.Context) ([]Monitor, error) {
	monitors, err := queryRows(ctx, database, scanMonitor, `SELECT `+monitorColumns+` FROM monitor WHERE active = 1 ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list active monitors: %w", err)
	}
	return monitors, nil
}

// UpdateMonitor never writes the certificate fields, so an edit cannot undo
// an alert the scheduler just recorded (SetCert). It clears them when the
// type or target changes: on the right of = SQLite reads the old values.
func (database *DB) UpdateMonitor(ctx context.Context, monitor Monitor) (Monitor, error) {
	err := database.execOne(ctx, `
		UPDATE monitor SET
			cert_expires_at      = iif(type = ?1 AND target = ?2, cert_expires_at, NULL),
			cert_alert_threshold = iif(type = ?1 AND target = ?2, cert_alert_threshold, NULL),
			type = ?1, target = ?2, name = ?3, interval_s = ?4, timeout_s = ?5, retries = ?6,
			keyword = ?7, ignore_tls = ?8, active = ?9, updated_at = ?10
		WHERE id = ?11`,
		monitor.Type, monitor.Target, monitor.Name, seconds(monitor.Interval), seconds(monitor.Timeout), monitor.Retries,
		nullString(monitor.Keyword), monitor.IgnoreTLS, monitor.Active, now().Unix(), monitor.ID)
	if err != nil {
		return Monitor{}, fmt.Errorf("update monitor %d: %w", monitor.ID, err)
	}
	return database.GetMonitor(ctx, monitor.ID)
}

func (database *DB) SetCert(ctx context.Context, monitorID int64, expiresAt time.Time, alertDays int) error {
	err := database.execOne(ctx, `UPDATE monitor SET cert_expires_at = ?, cert_alert_threshold = ? WHERE id = ?`,
		expiresAt.Unix(), nullInt(alertDays), monitorID)
	if err != nil {
		return fmt.Errorf("set certificate of monitor %d: %w", monitorID, err)
	}
	return nil
}

func (database *DB) DeleteMonitor(ctx context.Context, id int64) error {
	if err := database.execOne(ctx, `DELETE FROM monitor WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete monitor %d: %w", id, err)
	}
	return nil
}

func seconds(duration time.Duration) int64 {
	return int64(duration / time.Second)
}
