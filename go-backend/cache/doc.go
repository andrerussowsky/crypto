// Package cache provides a goroutine-safe in-memory key/value store
// with per-entry TTL expiration and cumulative hit/miss telemetry.
//
// # Usage
//
//	c := cache.New(5 * time.Minute)
//
//	c.Set("users", usersSlice)
//
//	if v, ok := c.Get("users"); ok {
//	    return v.([]datastore.User)
//	}
//
//	c.Invalidate("users")                 // remove one key
//	c.InvalidatePrefix("tasks:")          // remove all task variants
//
//	hits, misses := c.Stats()
//
// # Concurrency
//
// Get acquires a shared read-lock so many goroutines can read concurrently.
// Hit and miss counters are updated with atomic operations, avoiding the
// need to promote to a write-lock on the hot read path.
//
// Set, Invalidate, and InvalidatePrefix acquire an exclusive write-lock.
//
// # Expiry
//
// Entries are not actively evicted. An expired entry is detected lazily on
// the next Get call and counts as a cache miss. If the same key is Set
// again the new entry replaces the old one regardless of expiry state.
package cache
