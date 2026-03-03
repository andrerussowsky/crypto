package cache_test

import (
	"testing"
	"time"

	"go-backend/cache"
)

// ── Get / Set ─────────────────────────────────────────────────────────────────

func TestSet_Get_ReturnsStoredValue(t *testing.T) {
	c := cache.New(time.Minute)
	c.Set("key", "hello")

	got, ok := c.Get("key")
	if !ok {
		t.Fatal("Get() ok = false, want true")
	}
	if got != "hello" {
		t.Errorf("Get() = %v, want %q", got, "hello")
	}
}

func TestGet_MissingKey_ReturnsFalse(t *testing.T) {
	c := cache.New(time.Minute)
	_, ok := c.Get("nonexistent")
	if ok {
		t.Error("Get(missing) ok = true, want false")
	}
}

func TestGet_ExpiredEntry_ReturnsFalse(t *testing.T) {
	// Use a very short TTL so we can test expiry without sleeping long.
	c := cache.New(10 * time.Millisecond)
	c.Set("key", "value")
	time.Sleep(20 * time.Millisecond)

	_, ok := c.Get("key")
	if ok {
		t.Error("Get() on expired entry ok = true, want false")
	}
}

func TestSet_OverwritesExistingKey(t *testing.T) {
	c := cache.New(time.Minute)
	c.Set("k", "first")
	c.Set("k", "second")

	got, ok := c.Get("k")
	if !ok || got != "second" {
		t.Errorf("Get() = %v, %v; want %q, true", got, ok, "second")
	}
}

func TestCache_StoresAnyValueType(t *testing.T) {
	c := cache.New(time.Minute)

	c.Set("int", 42)
	c.Set("slice", []string{"a", "b"})
	c.Set("map", map[string]int{"x": 1})

	if v, ok := c.Get("int"); !ok || v.(int) != 42 {
		t.Errorf("int value = %v, want 42", v)
	}
	if _, ok := c.Get("slice"); !ok {
		t.Error("slice value not found")
	}
}

// ── Invalidate ────────────────────────────────────────────────────────────────

func TestInvalidate_RemovesKey(t *testing.T) {
	c := cache.New(time.Minute)
	c.Set("key", "value")
	c.Invalidate("key")

	_, ok := c.Get("key")
	if ok {
		t.Error("Get() after Invalidate ok = true, want false")
	}
}

func TestInvalidate_MissingKey_NoError(t *testing.T) {
	c := cache.New(time.Minute)
	// Should not panic.
	c.Invalidate("does-not-exist")
}

// ── InvalidatePrefix ─────────────────────────────────────────────────────────

func TestInvalidatePrefix_RemovesMatchingKeys(t *testing.T) {
	c := cache.New(time.Minute)
	c.Set("tasks:pending:", "p")
	c.Set("tasks:completed:1", "c1")
	c.Set("tasks::", "all")
	c.Set("users", "u") // should NOT be removed

	c.InvalidatePrefix("tasks:")

	for _, key := range []string{"tasks:pending:", "tasks:completed:1", "tasks::"} {
		if _, ok := c.Get(key); ok {
			t.Errorf("Get(%q) ok = true after InvalidatePrefix, want false", key)
		}
	}
	if _, ok := c.Get("users"); !ok {
		t.Error("Get(users) ok = false after InvalidatePrefix — should be unaffected")
	}
}

func TestInvalidatePrefix_EmptyPrefix_RemovesAll(t *testing.T) {
	c := cache.New(time.Minute)
	c.Set("a", 1)
	c.Set("b", 2)
	c.InvalidatePrefix("") // every key starts with ""

	if _, ok := c.Get("a"); ok {
		t.Error("Get(a) ok = true after InvalidatePrefix(''), want false")
	}
	if _, ok := c.Get("b"); ok {
		t.Error("Get(b) ok = true after InvalidatePrefix(''), want false")
	}
}

func TestInvalidatePrefix_NoMatch_LeavesOtherKeys(t *testing.T) {
	c := cache.New(time.Minute)
	c.Set("users", "u")
	c.InvalidatePrefix("tasks:")
	if _, ok := c.Get("users"); !ok {
		t.Error("Get(users) ok = false after unrelated InvalidatePrefix, want true")
	}
}

// ── Stats ─────────────────────────────────────────────────────────────────────

func TestStats_InitiallyZero(t *testing.T) {
	c := cache.New(time.Minute)
	hits, misses := c.Stats()
	if hits != 0 || misses != 0 {
		t.Errorf("initial stats = hits:%d misses:%d, want 0,0", hits, misses)
	}
}

func TestStats_HitAndMissCounters(t *testing.T) {
	c := cache.New(time.Minute)
	c.Set("key", "value")

	c.Get("key")          // hit
	c.Get("key")          // hit
	c.Get("nonexistent")  // miss

	hits, misses := c.Stats()
	if hits != 2 {
		t.Errorf("hits = %d, want 2", hits)
	}
	if misses != 1 {
		t.Errorf("misses = %d, want 1", misses)
	}
}

func TestStats_ExpiredEntryCountsAsMiss(t *testing.T) {
	c := cache.New(10 * time.Millisecond)
	c.Set("key", "value")
	time.Sleep(20 * time.Millisecond)

	c.Get("key") // expired → miss

	_, misses := c.Stats()
	if misses != 1 {
		t.Errorf("misses = %d, want 1 after expired entry", misses)
	}
}

func TestStats_IncrementAfterInvalidate(t *testing.T) {
	c := cache.New(time.Minute)
	c.Set("k", 1)
	c.Get("k")       // hit
	c.Invalidate("k")
	c.Get("k")       // miss (key gone)

	hits, misses := c.Stats()
	if hits != 1 || misses != 1 {
		t.Errorf("stats = hits:%d misses:%d, want 1,1", hits, misses)
	}
}
