package db

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// Small batches hold the write lock only briefly, so checks can keep
// writing heartbeats during a large prune.
const pruneBatchSize = 5000

func (database *DB) PruneHeartbeats(ctx context.Context, cutoff time.Time) (int64, error) {
	ids, err := database.monitorIDs(ctx)
	if err != nil {
		return 0, err
	}

	var total int64
	for _, id := range ids {
		for {
			res, err := database.ExecContext(ctx, `
				DELETE FROM heartbeat WHERE rowid IN (
					SELECT rowid FROM heartbeat WHERE monitor_id = ? AND time < ? LIMIT ?)`,
				id, cutoff.Unix(), pruneBatchSize)
			if err != nil {
				return total, fmt.Errorf("prune heartbeats: %w", err)
			}
			count, _ := res.RowsAffected()
			total += count
			if count < pruneBatchSize {
				break
			}
		}
	}

	if _, err := database.ExecContext(ctx, "PRAGMA incremental_vacuum"); err != nil {
		return total, fmt.Errorf("incremental vacuum: %w", err)
	}
	return total, nil
}

func (database *DB) monitorIDs(ctx context.Context) ([]int64, error) {
	scanID := func(row scanner) (int64, error) {
		var id int64
		err := row.Scan(&id)
		return id, err
	}
	ids, err := queryRows(ctx, database, scanID, `SELECT id FROM monitor ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list monitor ids: %w", err)
	}
	return ids, nil
}

func (database *DB) RunRetention(ctx context.Context, retentionDays int, log *slog.Logger) {
	keep := time.Duration(retentionDays) * 24 * time.Hour
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()

	for {
		start := time.Now()
		count, err := database.PruneHeartbeats(ctx, start.Add(-keep))
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			log.Error("retention: prune failed", "err", err)
		case count > 0:
			log.Info("retention: pruned old heartbeats", "rows", count, "duration", time.Since(start).Round(time.Millisecond))
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
