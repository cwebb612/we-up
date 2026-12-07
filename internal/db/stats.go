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
		return Stats{}, fmt.Errorf("stats of monitor %d: %w", monitorID, err)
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

// Duration is how long the outage lasted, or has lasted until now.
func (o Outage) Duration(now time.Time) time.Duration {
	if o.End != nil {
		return o.End.Sub(o.Start)
	}
	return now.Sub(o.Start)
}

// Outages returns a monitor's outages that started at or after since,
// newest first, at most limit of them.
func (d *DB) Outages(ctx context.Context, monitorID int64, since time.Time, limit int) ([]Outage, error) {
	// Keep only the heartbeats where the status changes between UP and DOWN
	// (PENDING is skipped). Each DOWN row then starts an outage, and the UP
	// row after it ends that outage. The inner query also reads the last UP
	// or DOWN row before since, so a DOWN row just after since that
	// continues an older outage is not taken as a new start.
	changes, err := queryRows(ctx, d, scanHeartbeat, `
		SELECT `+heartbeatColumns+` FROM (
			SELECT *, lag(status) OVER (ORDER BY time, rowid) AS prev
			FROM heartbeat
			WHERE monitor_id = ?1 AND status IN (0, 1)
			  AND time >= coalesce((SELECT max(time) FROM heartbeat
			                        WHERE monitor_id = ?1 AND status IN (0, 1) AND time < ?2), ?2)
		)
		WHERE time >= ?2 AND (prev IS NULL OR status != prev)
		ORDER BY time`, monitorID, unixOrZero(since))
	if err != nil {
		return nil, fmt.Errorf("outages of monitor %d: %w", monitorID, err)
	}

	var outages []Outage
	for _, hb := range changes {
		switch {
		case hb.Status == StatusDown:
			outages = append(outages, Outage{Start: hb.Time, Message: hb.Message})
		case len(outages) > 0:
			outages[len(outages)-1].End = &hb.Time
		}
	}

	slices.Reverse(outages) // newest first
	return outages[:min(limit, len(outages))], nil
}
