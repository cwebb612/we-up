package db

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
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

// MarshalText makes a Status appear as "up", "down", or "pending" in JSON.
func (s Status) MarshalText() ([]byte, error) {
	return []byte(s.String()), nil
}

// UnmarshalText is the reverse of MarshalText.
func (s *Status) UnmarshalText(text []byte) error {
	for _, st := range []Status{StatusDown, StatusUp, StatusPending} {
		if string(text) == st.String() {
			*s = st
			return nil
		}
	}
	return fmt.Errorf("unknown status %q", text)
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
	_, err := d.ExecContext(ctx, `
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
	return d.Heartbeats(ctx, monitorID, time.Time{}, time.Time{}, limit)
}

// Heartbeats returns the newest `limit` heartbeats of a monitor between since
// and until (both inclusive; a zero time means no bound), oldest first.
func (d *DB) Heartbeats(ctx context.Context, monitorID int64, since, until time.Time, limit int) ([]Heartbeat, error) {
	sinceUnix, untilUnix := int64(0), int64(math.MaxInt64)
	if !since.IsZero() {
		sinceUnix = since.Unix()
	}
	if !until.IsZero() {
		untilUnix = until.Unix()
	}

	rows, err := d.QueryContext(ctx, `
		SELECT monitor_id, time, status, fail_count, latency_ms, message
		FROM heartbeat
		WHERE monitor_id = ? AND time BETWEEN ? AND ?
		ORDER BY time DESC, rowid DESC
		LIMIT ?`, monitorID, sinceUnix, untilUnix, limit)
	if err != nil {
		return nil, fmt.Errorf("list heartbeats: %w", err)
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
			return nil, fmt.Errorf("list heartbeats: %w", err)
		}
		hb.Time = time.Unix(unix, 0).UTC()
		if latency.Valid {
			hb.LatencyMs = &latency.Int64
		}
		hb.Message = message.String
		out = append(out, hb)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list heartbeats: %w", err)
	}
	slices.Reverse(out) // oldest first
	return out, nil
}

// DownSince returns the start of a monitor's current outage: the first DOWN
// heartbeat after the last heartbeat that was not DOWN. Call it only when the
// latest heartbeat is DOWN. It returns the zero time if there is none.
func (d *DB) DownSince(ctx context.Context, monitorID int64) (time.Time, error) {
	var since sql.NullInt64
	err := d.QueryRowContext(ctx, `
		SELECT min(time) FROM heartbeat
		WHERE monitor_id = ?1 AND status = 0
		  AND time > coalesce((SELECT max(time) FROM heartbeat WHERE monitor_id = ?1 AND status != 0), -1)`,
		monitorID).Scan(&since)
	if err != nil {
		return time.Time{}, fmt.Errorf("down since: %w", err)
	}
	if !since.Valid {
		return time.Time{}, nil
	}
	return time.Unix(since.Int64, 0).UTC(), nil
}
