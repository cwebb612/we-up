package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"
)

type Stats struct {
	Up, Down     int
	AvgLatencyMs *float64
}

func (stats Stats) Uptime() *float64 {
	if stats.Up+stats.Down == 0 {
		return nil
	}
	uptime := float64(stats.Up) / float64(stats.Up+stats.Down)
	return &uptime
}

func (database *DB) MonitorStats(ctx context.Context, monitorID int64, since time.Time) (Stats, error) {
	var (
		stats   Stats
		latency sql.NullFloat64
	)
	err := database.QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE status = 1),
		       count(*) FILTER (WHERE status = 0),
		       avg(latency_ms) FILTER (WHERE status = 1)
		FROM heartbeat
		WHERE monitor_id = ? AND time >= ?`, monitorID, since.Unix()).Scan(&stats.Up, &stats.Down, &latency)
	if err != nil {
		return Stats{}, fmt.Errorf("stats of monitor %d: %w", monitorID, err)
	}
	if latency.Valid {
		stats.AvgLatencyMs = &latency.Float64
	}
	return stats, nil
}

type LatencyPoint struct {
	Time         time.Time
	AvgLatencyMs float64
}

func (database *DB) Latency(ctx context.Context, monitorID int64, since time.Time, bucket time.Duration) ([]LatencyPoint, error) {
	scanPoint := func(row scanner) (LatencyPoint, error) {
		var (
			point LatencyPoint
			unix  int64
		)
		err := row.Scan(&unix, &point.AvgLatencyMs)
		point.Time = fromUnix(unix)
		return point, err
	}
	points, err := queryRows(ctx, database, scanPoint, `
		SELECT (time / ?2) * ?2 AS bucket, avg(latency_ms)
		FROM heartbeat
		WHERE monitor_id = ?1 AND time >= ?3 AND status = 1 AND latency_ms IS NOT NULL
		GROUP BY bucket
		ORDER BY bucket`, monitorID, seconds(bucket), since.Unix())
	if err != nil {
		return nil, fmt.Errorf("latency of monitor %d: %w", monitorID, err)
	}
	return points, nil
}

type Outage struct {
	Start   time.Time
	End     *time.Time
	Message string
}

func (outage Outage) Duration(now time.Time) time.Duration {
	if outage.End != nil {
		return outage.End.Sub(outage.Start)
	}
	return now.Sub(outage.Start)
}

func (database *DB) Outages(ctx context.Context, monitorID int64, since time.Time, limit int) ([]Outage, error) {
	// Keep the UP and DOWN heartbeats where the status changes. Each DOWN
	// then starts an outage and the next UP ends it. The last change before
	// since is read too, so an outage that started earlier is not shown as
	// starting at since.
	changes, err := queryRows(ctx, database, scanHeartbeat, `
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
	for _, heartbeat := range changes {
		switch {
		case heartbeat.Status == StatusDown:
			outages = append(outages, Outage{Start: heartbeat.Time, Message: heartbeat.Message})
		case len(outages) > 0:
			outages[len(outages)-1].End = &heartbeat.Time
		}
	}

	slices.Reverse(outages)
	return outages[:min(limit, len(outages))], nil
}
