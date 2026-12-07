package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Status is the result of a check. The numbers match Uptime Kuma.
type Status int

const (
	StatusDown    Status = 0
	StatusUp      Status = 1
	StatusPending Status = 2
)

func (s Status) String() string {
	switch s {
	case StatusDown:
		return "down"
	case StatusUp:
		return "up"
	case StatusPending:
		return "pending"
	default:
		return fmt.Sprintf("status(%d)", int(s))
	}
}

// Heartbeat is the stored result of one check.
type Heartbeat struct {
	MonitorID int64
	Time      time.Time // whole seconds, UTC
	Status    Status
	FailCount int    // failed checks in a row, including this one
	LatencyMs *int64 // nil when the check got no answer
	Message   string
}

// InsertHeartbeat stores one check result.
func (d *DB) InsertHeartbeat(ctx context.Context, hb Heartbeat) error {
	_, err := d.Write.ExecContext(ctx, `
		INSERT INTO heartbeat (monitor_id, time, status, fail_count, latency_ms, message)
		VALUES (?, ?, ?, ?, ?, ?)`,
		hb.MonitorID, hb.Time.Unix(), hb.Status, hb.FailCount, hb.LatencyMs, nullString(hb.Message))
	if err != nil {
		return fmt.Errorf("insert heartbeat: %w", err)
	}
	return nil
}

// RecentHeartbeats returns the newest heartbeats of a monitor, oldest first.
func (d *DB) RecentHeartbeats(ctx context.Context, monitorID int64, limit int) ([]Heartbeat, error) {
	rows, err := d.Read.QueryContext(ctx, `
		SELECT monitor_id, time, status, fail_count, latency_ms, message
		FROM heartbeat
		WHERE monitor_id = ?
		ORDER BY time DESC, rowid DESC
		LIMIT ?`, monitorID, limit)
	if err != nil {
		return nil, fmt.Errorf("recent heartbeats: %w", err)
	}
	defer rows.Close()

	var out []Heartbeat
	for rows.Next() {
		var (
			hb      Heartbeat
			unix    int64
			latency sql.NullInt64
			message sql.NullString
		)
		if err := rows.Scan(&hb.MonitorID, &unix, &hb.Status, &hb.FailCount, &latency, &message); err != nil {
			return nil, fmt.Errorf("recent heartbeats: %w", err)
		}
		hb.Time = time.Unix(unix, 0).UTC()
		if latency.Valid {
			hb.LatencyMs = &latency.Int64
		}
		hb.Message = message.String
		out = append(out, hb)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("recent heartbeats: %w", err)
	}

	// Reverse to oldest first.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// DownSince returns the time of the first DOWN heartbeat of the current
// outage: the first DOWN after the most recent UP. It returns nil if the
// monitor's latest heartbeat is not DOWN.
func (d *DB) DownSince(ctx context.Context, monitorID int64) (*time.Time, error) {
	var since sql.NullInt64
	err := d.Read.QueryRowContext(ctx, `
		SELECT min(time) FROM heartbeat
		WHERE monitor_id = ?1
		  AND status = 0
		  AND time > coalesce((SELECT max(time) FROM heartbeat WHERE monitor_id = ?1 AND status = 1), -1)
		  AND (SELECT status FROM heartbeat WHERE monitor_id = ?1 ORDER BY time DESC, rowid DESC LIMIT 1) = 0`,
		monitorID).Scan(&since)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("down since: %w", err)
	}
	return fromUnixNull(since), nil
}
