package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"
)

// Stats summarizes a monitor's heartbeats over a time window.
type Stats struct {
	Up, Down     int      // UP and DOWN heartbeats; PENDING is not counted
	AvgLatencyMs *float64 // average latency of UP heartbeats; nil if none
}

// Uptime returns Up / (Up + Down), or nil when there are no UP or DOWN
// heartbeats in the window.
func (s Stats) Uptime() *float64 {
	if s.Up+s.Down == 0 {
		return nil
	}
	u := float64(s.Up) / float64(s.Up+s.Down)
	return &u
}

// MonitorStats counts a monitor's heartbeats since the given time.
func (d *DB) MonitorStats(ctx context.Context, monitorID int64, since time.Time) (Stats, error) {
	var (
		st      Stats
		latency sql.NullFloat64
	)
	err := d.QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE status = 1),
		       count(*) FILTER (WHERE status = 0),
		       avg(latency_ms) FILTER (WHERE status = 1)
		FROM heartbeat
		WHERE monitor_id = ? AND time >= ?`, monitorID, since.Unix()).Scan(&st.Up, &st.Down, &latency)
	if err != nil {
		return Stats{}, fmt.Errorf("monitor stats: %w", err)
	}
	if latency.Valid {
		st.AvgLatencyMs = &latency.Float64
	}
	return st, nil
}

// Outage is a run of DOWN heartbeats. It starts at the first DOWN heartbeat
// and ends at the next UP heartbeat.
type Outage struct {
	Start   time.Time
	End     *time.Time // nil while the outage is still going on
	Message string     // the error message of the first DOWN heartbeat
}

// Outages returns a monitor's outages that started at or after since,
// newest first, at most limit of them.
func (d *DB) Outages(ctx context.Context, monitorID int64, since time.Time, limit int) ([]Outage, error) {
	// Keep only the heartbeats where the status changes between UP and DOWN
	// (PENDING is skipped). Each DOWN row then starts an outage, and the
	// UP row after it ends that outage.
	rows, err := d.QueryContext(ctx, `
		SELECT time, status, message FROM (
			SELECT time, status, message, lag(status) OVER (ORDER BY time, rowid) AS prev
			FROM heartbeat
			WHERE monitor_id = ? AND status IN (0, 1) AND time >= ?
		)
		WHERE prev IS NULL OR status != prev
		ORDER BY time`, monitorID, since.Unix())
	if err != nil {
		return nil, fmt.Errorf("list outages: %w", err)
	}
	defer rows.Close()

	var outages []Outage
	for rows.Next() {
		var (
			unix    int64
			status  Status
			message sql.NullString
		)
		if err := rows.Scan(&unix, &status, &message); err != nil {
			return nil, fmt.Errorf("list outages: %w", err)
		}
		t := time.Unix(unix, 0).UTC()
		switch {
		case status == StatusDown:
			outages = append(outages, Outage{Start: t, Message: message.String})
		case len(outages) > 0 && outages[len(outages)-1].End == nil:
			outages[len(outages)-1].End = &t
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list outages: %w", err)
	}

	// Newest first, then apply the limit.
	slices.Reverse(outages)
	if len(outages) > limit {
		outages = outages[:limit]
	}
	return outages, nil
}
