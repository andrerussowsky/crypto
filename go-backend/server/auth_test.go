package server_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"go-backend/datastore"
	"go-backend/server"
)

// ── KeyStore unit tests ───────────────────────────────────────────────────────

func TestKeyStore_Valid_RecognisesRegisteredKey(t *testing.T) {
	ks := server.NewKeyStore("secret-abc", "secret-xyz")
	if !ks.Valid("secret-abc") {
		t.Error("Valid(secret-abc) = false, want true")
	}
	if !ks.Valid("secret-xyz") {
		t.Error("Valid(secret-xyz) = false, want true")
	}
}

func TestKeyStore_Valid_RejectsUnknownKey(t *testing.T) {
	ks := server.NewKeyStore("real-key")
	if ks.Valid("fake-key") {
		t.Error("Valid(fake-key) = true, want false")
	}
}

func TestKeyStore_Valid_EmptyKeyAlwaysFalse(t *testing.T) {
	ks := server.NewKeyStore("real-key")
	if ks.Valid("") {
		t.Error("Valid('') = true, want false")
	}
}

func TestKeyStore_Len_ReturnsCorrectCount(t *testing.T) {
	ks := server.NewKeyStore("k1", "k2", "k3")
	if ks.Len() != 3 {
		t.Errorf("Len() = %d, want 3", ks.Len())
	}
}

func TestKeyStore_DropsEmptyAndWhitespaceKeys(t *testing.T) {
	ks := server.NewKeyStore("valid", "", "  ", "\t")
	if ks.Len() != 1 {
		t.Errorf("Len() = %d, want 1 (empty/whitespace keys should be dropped)", ks.Len())
	}
}

func TestKeyStore_TrimsWhitespaceFromKeys(t *testing.T) {
	ks := server.NewKeyStore("  my-key  ")
	if !ks.Valid("my-key") {
		t.Error("Valid(my-key) = false after whitespace trim, want true")
	}
}

// ── Auth middleware integration tests ─────────────────────────────────────────

// newAuthServer creates a test server with the provided API keys configured.
func newAuthServer(t *testing.T, keys ...string) *httptest.Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth_test.json")
	store, err := datastore.NewStore(path)
	if err != nil {
		t.Fatalf("newAuthServer: %v", err)
	}
	cfg := server.Config{
		Keys: server.NewKeyStore(keys...),
	}
	ts := httptest.NewServer(server.New(store, cfg).Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestAuth_NoKey_Returns401(t *testing.T) {
	ts := newAuthServer(t, "valid-key")
	resp, _ := http.Get(ts.URL + "/api/users")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no key: status = %d, want 401", resp.StatusCode)
	}
}

func TestAuth_NoKey_SetsWWWAuthenticateHeader(t *testing.T) {
	ts := newAuthServer(t, "valid-key")
	resp, _ := http.Get(ts.URL + "/api/users")
	if hdr := resp.Header.Get("WWW-Authenticate"); hdr == "" {
		t.Error("WWW-Authenticate header missing on 401 response")
	}
}

func TestAuth_ValidKey_Returns200(t *testing.T) {
	ts := newAuthServer(t, "valid-key")
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/users", nil)
	req.Header.Set("X-API-Key", "valid-key")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("valid key: status = %d, want 200", resp.StatusCode)
	}
}

func TestAuth_InvalidKey_Returns401(t *testing.T) {
	ts := newAuthServer(t, "valid-key")
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/users", nil)
	req.Header.Set("X-API-Key", "wrong-key")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong key: status = %d, want 401", resp.StatusCode)
	}
}

func TestAuth_ErrorResponse_HasErrorField(t *testing.T) {
	ts := newAuthServer(t, "valid-key")
	resp, _ := http.Get(ts.URL + "/api/users")
	msg := errorMsg(t, resp)
	if msg == "" {
		t.Error("401 response missing 'error' field")
	}
}

func TestAuth_AllAPIRoutes_RequireKey(t *testing.T) {
	ts := newAuthServer(t, "secret")

	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/users"},
		{http.MethodGet, "/api/users/1"},
		{http.MethodGet, "/api/tasks"},
		{http.MethodGet, "/api/tasks/1"},
		{http.MethodGet, "/cache/stats"},
		{http.MethodGet, "/health"},
	}

	for _, r := range routes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			req, _ := http.NewRequest(r.method, ts.URL+r.path, nil)
			resp, _ := http.DefaultClient.Do(req)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("no key on %s %s = %d, want 401", r.method, r.path, resp.StatusCode)
			}
		})
	}
}

func TestAuth_DevMode_NoKeysConfigured_AllowsRequests(t *testing.T) {
	// When no keys are configured the server runs in dev mode (auth disabled).
	ts := newAuthServer(t /* no keys */)
	resp, _ := http.Get(ts.URL + "/api/users")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("dev mode with no key: status = %d, want 200", resp.StatusCode)
	}
}

func TestAuth_MultipleKeys_AllAccepted(t *testing.T) {
	ts := newAuthServer(t, "key-one", "key-two", "key-three")
	for _, key := range []string{"key-one", "key-two", "key-three"} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/users", nil)
		req.Header.Set("X-API-Key", key)
		resp, _ := http.DefaultClient.Do(req)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("key %q: status = %d, want 200", key, resp.StatusCode)
		}
	}
}
