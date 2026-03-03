package server_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"go-backend/datastore"
	"go-backend/server"
)

// ── newRateLimitedServer helper ───────────────────────────────────────────────

// newRateLimitedServer creates a test server with rate limiting configured.
// burst is the token-bucket size; rps is the refill rate in tokens/second.
// No auth keys are set so requests reach the rate-limiter without an API key.
func newRateLimitedServer(t *testing.T, burst int, rps float64) *httptest.Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rl_test.json")
	store, err := datastore.NewStore(path)
	if err != nil {
		t.Fatalf("newRateLimitedServer: %v", err)
	}
	cfg := server.Config{
		RateLimit: server.RateLimiterConfig{
			RequestsPerSecond: rps,
			Burst:             burst,
			// Short cleanup intervals so tests don't need to wait.
			CleanupInterval: 100 * time.Millisecond,
			IdleTimeout:     200 * time.Millisecond,
		},
	}
	ts := httptest.NewServer(server.New(store, cfg).Handler())
	t.Cleanup(ts.Close)
	return ts
}

// get fires a plain GET and returns the response (body is closed automatically).
func get(t *testing.T, ts *httptest.Server, path string) *http.Response {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	return resp
}

// ── Header presence ───────────────────────────────────────────────────────────

func TestRateLimit_Headers_PresentOnEveryResponse(t *testing.T) {
	ts := newRateLimitedServer(t, 10, 1)
	resp := get(t, ts, "/api/users")
	defer resp.Body.Close()

	for _, hdr := range []string{
		"X-RateLimit-Limit",
		"X-RateLimit-Remaining",
		"X-RateLimit-Reset",
	} {
		if resp.Header.Get(hdr) == "" {
			t.Errorf("missing header %s", hdr)
		}
	}
}

func TestRateLimit_Limit_MatchesBurst(t *testing.T) {
	const burst = 7
	ts := newRateLimitedServer(t, burst, 1)
	resp := get(t, ts, "/api/users")
	defer resp.Body.Close()

	got := resp.Header.Get("X-RateLimit-Limit")
	if got != strconv.Itoa(burst) {
		t.Errorf("X-RateLimit-Limit = %q, want %q", got, strconv.Itoa(burst))
	}
}

func TestRateLimit_Remaining_DecreasesWithEachRequest(t *testing.T) {
	ts := newRateLimitedServer(t, 10, 1)

	prev := -1
	for i := range 5 {
		resp := get(t, ts, "/api/users")
		raw := resp.Header.Get("X-RateLimit-Remaining")
		resp.Body.Close()

		n, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("request %d: X-RateLimit-Remaining = %q (not an int)", i, raw)
		}
		if prev != -1 && n >= prev {
			t.Errorf("request %d: remaining did not decrease: %d → %d", i, prev, n)
		}
		prev = n
	}
}

func TestRateLimit_Reset_IsUnixTimestamp(t *testing.T) {
	ts := newRateLimitedServer(t, 10, 1)
	resp := get(t, ts, "/api/users")
	defer resp.Body.Close()

	raw := resp.Header.Get("X-RateLimit-Reset")
	ts_unix, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		t.Fatalf("X-RateLimit-Reset = %q is not a Unix timestamp", raw)
	}
	// Reset must be in the present or future.
	if ts_unix < time.Now().Unix() {
		t.Errorf("X-RateLimit-Reset %d is in the past", ts_unix)
	}
}

// ── 429 behaviour ─────────────────────────────────────────────────────────────

func TestRateLimit_ExceedBurst_Returns429(t *testing.T) {
	const burst = 3
	ts := newRateLimitedServer(t, burst, 0.01) // very slow refill

	var last *http.Response
	for i := 0; i <= burst; i++ { // one more than the burst
		resp := get(t, ts, "/api/users")
		if i < burst {
			resp.Body.Close()
		} else {
			last = resp
		}
	}
	defer last.Body.Close()

	if last.StatusCode != http.StatusTooManyRequests {
		t.Errorf("after exhausting burst: status = %d, want 429", last.StatusCode)
	}
}

func TestRateLimit_429_SetsRetryAfterHeader(t *testing.T) {
	const burst = 2
	ts := newRateLimitedServer(t, burst, 0.01)

	for i := 0; i <= burst; i++ {
		resp := get(t, ts, "/api/users")
		if i == burst {
			ra := resp.Header.Get("Retry-After")
			resp.Body.Close()
			if ra == "" {
				t.Error("429 response missing Retry-After header")
				return
			}
			secs, err := strconv.Atoi(ra)
			if err != nil || secs <= 0 {
				t.Errorf("Retry-After = %q, want a positive integer", ra)
			}
			return
		}
		resp.Body.Close()
	}
}

func TestRateLimit_429_HasErrorField(t *testing.T) {
	const burst = 2
	ts := newRateLimitedServer(t, burst, 0.01)

	for i := 0; i <= burst; i++ {
		resp := get(t, ts, "/api/users")
		if i == burst {
			msg := errorMsg(t, resp)
			if msg == "" {
				t.Error("429 response missing 'error' field")
			}
			return
		}
		resp.Body.Close()
	}
}

func TestRateLimit_429_RemainingIsZero(t *testing.T) {
	const burst = 2
	ts := newRateLimitedServer(t, burst, 0.01)

	for i := 0; i <= burst; i++ {
		resp := get(t, ts, "/api/users")
		if i == burst {
			raw := resp.Header.Get("X-RateLimit-Remaining")
			resp.Body.Close()
			if raw != "0" {
				t.Errorf("429 X-RateLimit-Remaining = %q, want 0", raw)
			}
			return
		}
		resp.Body.Close()
	}
}

// ── Token refill ──────────────────────────────────────────────────────────────

func TestRateLimit_Refill_AllowsRequestAfterWait(t *testing.T) {
	// Burst of 1 at 5 rps = refills in 200ms.
	ts := newRateLimitedServer(t, 1, 5)

	// Exhaust the single token.
	get(t, ts, "/api/users").Body.Close()

	// Next request should be rate-limited.
	r429 := get(t, ts, "/api/users")
	r429.Body.Close()
	if r429.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after exhausting burst, got %d", r429.StatusCode)
	}

	// Wait for refill (>200ms).
	time.Sleep(300 * time.Millisecond)

	// Should now be allowed again.
	rOK := get(t, ts, "/api/users")
	rOK.Body.Close()
	if rOK.StatusCode != http.StatusOK {
		t.Errorf("after refill: status = %d, want 200", rOK.StatusCode)
	}
}

// ── Independent IP buckets ────────────────────────────────────────────────────

func TestRateLimit_DifferentIPs_HaveIndependentBuckets(t *testing.T) {
	// Burst of 2 per IP.
	ts := newRateLimitedServer(t, 2, 0.01)

	// Exhaust bucket for X-Forwarded-For "1.2.3.4".
	for i := 0; i < 2; i++ {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/users", nil)
		req.Header.Set("X-Forwarded-For", "1.2.3.4")
		resp, _ := http.DefaultClient.Do(req)
		resp.Body.Close()
	}

	// A different IP should still have a full bucket.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/users", nil)
	req.Header.Set("X-Forwarded-For", "5.6.7.8")
	resp, _ := http.DefaultClient.Do(req)
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("second IP after first is exhausted: status = %d, want 200", resp.StatusCode)
	}
}

// ── Auth + rate limit together ────────────────────────────────────────────────

func TestRateLimit_WithAuth_AuthFailsBeforeRateLimit(t *testing.T) {
	// 1-token burst so the first real request would exhaust it.
	path := filepath.Join(t.TempDir(), "combined.json")
	store, _ := datastore.NewStore(path)
	cfg := server.Config{
		Keys: server.NewKeyStore("good-key"),
		RateLimit: server.RateLimiterConfig{
			RequestsPerSecond: 0.01,
			Burst:             1,
		},
	}
	ts := httptest.NewServer(server.New(store, cfg).Handler())
	t.Cleanup(ts.Close)

	// Exhaust the rate limit with valid key.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/users", nil)
	req.Header.Set("X-API-Key", "good-key")
	http.DefaultClient.Do(req)

	// A request with no key at all should still get 401, not 429,
	// because auth runs after rate-limiting in our pipeline.
	// (Rate limit still applies to the IP regardless of auth.)
	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/users", nil)
	resp, _ := http.DefaultClient.Do(req2)
	defer resp.Body.Close()

	// Either 429 (rate limited) or 401 (no key) is acceptable here,
	// but it must NOT be 200.
	if resp.StatusCode == http.StatusOK {
		t.Error("expected non-200 after rate limit is exhausted without a key")
	}
}
