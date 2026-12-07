package api

import (
	"context"
	"sync"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

type statsCache struct {
	db      *db.DB
	mutex   sync.Mutex
	entries map[statsKey]statsEntry
}

const statsCacheTTL = time.Minute

type statsKey struct {
	monitorID int64
	window    time.Duration
}

type statsEntry struct {
	stats   db.Stats
	expires time.Time
}

func newStatsCache(database *db.DB) *statsCache {
	return &statsCache{db: database, entries: make(map[statsKey]statsEntry)}
}

func (cache *statsCache) get(ctx context.Context, monitorID int64, window time.Duration) (db.Stats, error) {
	key := statsKey{monitorID, window}
	now := time.Now()

	cache.mutex.Lock()
	entry, ok := cache.entries[key]
	cache.mutex.Unlock()
	if ok && now.Before(entry.expires) {
		return entry.stats, nil
	}

	stats, err := cache.db.MonitorStats(ctx, monitorID, now.Add(-window))
	if err != nil {
		return db.Stats{}, err
	}

	// An empty result is cheap to count again, and caching it would hide a
	// new monitor's first heartbeats for a minute.
	if stats.Up+stats.Down > 0 {
		cache.mutex.Lock()
		cache.entries[key] = statsEntry{stats: stats, expires: now.Add(statsCacheTTL)}
		cache.mutex.Unlock()
	}
	return stats, nil
}

func (cache *statsCache) forget(monitorID int64) {
	cache.mutex.Lock()
	defer cache.mutex.Unlock()
	for key := range cache.entries {
		if key.monitorID == monitorID {
			delete(cache.entries, key)
		}
	}
}
