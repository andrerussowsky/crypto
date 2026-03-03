// Package cache provides a simple in-memory key/value store with per-entry TTL
// expiration and basic hit/miss telemetry.
package cache

import (
	"sync"
	"sync/atomic"
	"time"
)

// Cache is a goroutine-safe in-memory store with expiring entries.
type Cache struct {
	mu         sync.RWMutex
	entries    map[string]entry
	expiration time.Duration

	// Counters are updated with atomic ops so we can hold an RLock during reads.
	hits   atomic.Int64
	misses atomic.Int64
}

// entry holds a cached value together with its absolute expiry timestamp.
type entry struct {
	value     any
	expiresAt time.Time
}

// New returns a Cache where every entry expires after ttl.
func New(ttl time.Duration) *Cache {
	return &Cache{
		entries:    make(map[string]entry),
		expiration: ttl,
	}
}

// Get retrieves the value for key.
// The second return value is false when the key is absent or has expired.
func (c *Cache) Get(key string) (any, bool) {
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()

	if !ok || time.Now().After(e.expiresAt) {
		c.misses.Add(1)
		return nil, false
	}
	c.hits.Add(1)
	return e.value, true
}

// Set stores value under key, overwriting any previous entry.
func (c *Cache) Set(key string, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = entry{
		value:     value,
		expiresAt: time.Now().Add(c.expiration),
	}
}

// Invalidate removes the entry for key, if present.
func (c *Cache) Invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

// InvalidatePrefix removes every entry whose key starts with prefix.
// Use this to bust all task-filter variants at once (e.g. "tasks:").
func (c *Cache) InvalidatePrefix(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			delete(c.entries, k)
		}
	}
}

// Stats returns the cumulative hit and miss counts since the Cache was created.
func (c *Cache) Stats() (hits, misses int64) {
	return c.hits.Load(), c.misses.Load()
}
