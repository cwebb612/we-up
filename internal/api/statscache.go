package api

import (
	"context"
	"sync"
	"time"

	"github.com/cwebb612/we-up/internal/db"
)

// statsCache keeps each (monitor, window) result for a minute. The
// dashboard polls every 10 s; this makes SQLite count heartbeats at most
// once a minute (PLAN.md section 3, "Data retention").
type statsCache struct {
	db      *db.DB
	mu      sync.Mutex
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

func newStatsCache(d *db.DB) *statsCache {
	return &statsCache{db: d, entries: make(map[statsKey]statsEntry)}
}

// get returns the stats of a monitor for the last `window`.
func (c *statsCache) get(ctx context.Context, monitorID int64, window time.Duration) (db.Stats, error) {
	key := statsKey{monitorID, window}
	now := time.Now()

	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && now.Before(e.expires) {
		return e.stats, nil
	}

	st, err := c.db.MonitorStats(ctx, monitorID, now.Add(-window))
	if err != nil {
		return db.Stats{}, err
	}
	// An empty result is cheap to count again, and caching it would hide a
	// new monitor's first heartbeats for a minute.
	if st.Up+st.Down > 0 {
		c.mu.Lock()
		c.entries[key] = statsEntry{stats: st, expires: now.Add(statsCacheTTL)}
		c.mu.Unlock()
	}
	return st, nil
}

// forget drops a deleted monitor's entries.
func (c *statsCache) forget(monitorID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		if key.monitorID == monitorID {
			delete(c.entries, key)
		}
	}
}
