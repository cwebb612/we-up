package db

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"time"
)

// Status values are stored in the database: never change them.
type Status int

const (
	StatusDown    Status = 0
	StatusUp      Status = 1
	StatusPending Status = 2
)

func (status Status) String() string {
	switch status {
	case StatusDown:
		return "down"
	case StatusUp:
		return "up"
	case StatusPending:
		return "pending"
	default:
		return fmt.Sprintf("status(%d)", int(status))
	}
}

func (status Status) MarshalText() ([]byte, error) {
	return []byte(status.String()), nil
}

func (status *Status) UnmarshalText(text []byte) error {
	for _, candidate := range []Status{StatusDown, StatusUp, StatusPending} {
		if string(text) == candidate.String() {
			*status = candidate
			return nil
		}
	}
	return fmt.Errorf("unknown status %q", text)
}

type Heartbeat struct {
	MonitorID int64
	Time      time.Time
	Status    Status
	FailCount int
	LatencyMs *int64
	Message   string
}

const heartbeatColumns = `monitor_id, time, status, fail_count, latency_ms, message`

func scanHeartbeat(row scanner) (Heartbeat, error) {
	var (
		heartbeat Heartbeat
		unix      int64
		latency   sql.NullInt64
		message   sql.NullString
	)
	if err := row.Scan(&heartbeat.MonitorID, &unix, &heartbeat.Status, &heartbeat.FailCount, &latency, &message); err != nil {
		return Heartbeat{}, err
	}
	heartbeat.Time = fromUnix(unix)
	if latency.Valid {
		heartbeat.LatencyMs = &latency.Int64
	}
	heartbeat.Message = message.String
	return heartbeat, nil
}

func (database *DB) InsertHeartbeat(ctx context.Context, heartbeat Heartbeat) error {
	_, err := database.ExecContext(ctx, `INSERT INTO heartbeat (`+heartbeatColumns+`) VALUES (?, ?, ?, ?, ?, ?)`,
		heartbeat.MonitorID, heartbeat.Time.Unix(), heartbeat.Status, heartbeat.FailCount, heartbeat.LatencyMs, nullString(heartbeat.Message))
	if err != nil {
		return fmt.Errorf("insert heartbeat: %w", err)
	}
	return nil
}

func (database *DB) RecentHeartbeats(ctx context.Context, monitorID int64, limit int) ([]Heartbeat, error) {
	return database.Heartbeats(ctx, monitorID, time.Time{}, time.Time{}, limit)
}

func (database *DB) Heartbeats(ctx context.Context, monitorID int64, since, until time.Time, limit int) ([]Heartbeat, error) {
	untilUnix := int64(math.MaxInt64)
	if !until.IsZero() {
		untilUnix = until.Unix()
	}
	beats, err := queryRows(ctx, database, scanHeartbeat, `
		SELECT `+heartbeatColumns+` FROM heartbeat
		WHERE monitor_id = ? AND time BETWEEN ? AND ?
		ORDER BY time DESC, rowid DESC
		LIMIT ?`, monitorID, unixOrZero(since), untilUnix, limit)
	if err != nil {
		return nil, fmt.Errorf("list heartbeats of monitor %d: %w", monitorID, err)
	}
	slices.Reverse(beats)
	return beats, nil
}

func (database *DB) DownSince(ctx context.Context, monitorID int64) (time.Time, error) {
	var since sql.NullInt64
	err := database.QueryRowContext(ctx, `
		SELECT min(time) FROM heartbeat
		WHERE monitor_id = ?1 AND status = 0
		  AND time > coalesce((SELECT max(time) FROM heartbeat WHERE monitor_id = ?1 AND status != 0), -1)`,
		monitorID).Scan(&since)
	if err != nil {
		return time.Time{}, fmt.Errorf("down since of monitor %d: %w", monitorID, err)
	}
	if start := fromUnixNull(since); start != nil {
		return *start, nil
	}
	return time.Time{}, nil
}

func unixOrZero(moment time.Time) int64 {
	if moment.IsZero() {
		return 0
	}
	return moment.Unix()
}
