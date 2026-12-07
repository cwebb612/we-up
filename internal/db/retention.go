package db

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// pruneBatchSize limits each DELETE so the write lock is held only briefly
// and checks can keep writing heartbeats during a large prune.
const pruneBatchSize = 5000

// PruneHeartbeats deletes heartbeats older than cutoff and returns how many
// rows it deleted. It works one monitor at a time so every DELETE uses the
// (monitor_id, time) index, then returns free pages to the file system.
func (d *DB) PruneHeartbeats(ctx context.Context, cutoff time.Time) (int64, error) {
	ids, err := d.monitorIDs(ctx)
	if err != nil {
		return 0, err
	}

	var total int64
	for _, id := range ids {
		for {
			res, err := d.Write.ExecContext(ctx, `
				DELETE FROM heartbeat WHERE rowid IN (
					SELECT rowid FROM heartbeat WHERE monitor_id = ? AND time < ? LIMIT ?)`,
				id, cutoff.Unix(), pruneBatchSize)
			if err != nil {
				return total, fmt.Errorf("prune heartbeats: %w", err)
			}
			n, _ := res.RowsAffected()
			total += n
			if n < pruneBatchSize {
				break
			}
		}
	}

	if _, err := d.Write.ExecContext(ctx, "PRAGMA incremental_vacuum"); err != nil {
		return total, fmt.Errorf("incremental vacuum: %w", err)
	}
	return total, nil
}

func (d *DB) monitorIDs(ctx context.Context) ([]int64, error) {
	rows, err := d.Read.QueryContext(ctx, `SELECT id FROM monitor ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list monitor ids: %w", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("list monitor ids: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RunRetention prunes heartbeats older than retentionDays once at start-up
// and then once a day, until ctx is cancelled.
func (d *DB) RunRetention(ctx context.Context, retentionDays int, log *slog.Logger) {
	keep := time.Duration(retentionDays) * 24 * time.Hour
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	for {
		start := time.Now()
		n, err := d.PruneHeartbeats(ctx, start.Add(-keep))
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			log.Error("retention: prune failed", "err", err)
		case n > 0:
			log.Info("retention: pruned old heartbeats", "rows", n, "duration", time.Since(start).Round(time.Millisecond))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
