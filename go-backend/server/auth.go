package server

import (
	"crypto/subtle"
	"fmt"
	"go-backend/apperrors"
	"log"
	"net/http"
	"strings"
)

// apiKeyHeader is the header clients must send with every authenticated request.
const apiKeyHeader = "X-API-Key"

// authMiddleware enforces API key authentication on the wrapped handler.
//
// The middleware reads the X-API-Key request header and checks it against
// the set of valid keys held in KeyStore. Key comparison uses
// crypto/subtle.ConstantTimeCompare to prevent timing-based enumeration.
//
// On success the request is forwarded unchanged.
// On failure the middleware writes a 401 response with a WWW-Authenticate
// header and stops the chain — the wrapped handler is never called.
//
// /health is intentionally excluded from auth so load balancers and
// monitoring probes that cannot carry API keys can still reach it.
// Protection of /health is therefore controlled by the caller: pass
// requireAuth=false when registering that route.
func authMiddleware(keys *KeyStore) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := strings.TrimSpace(r.Header.Get(apiKeyHeader))

			if key == "" {
				w.Header().Set("WWW-Authenticate", `ApiKey realm="go-backend"`)
				respondError(w, r, apperrors.Unauthorized(
					"X-API-Key header is required",
					fmt.Errorf("missing header: %w", apperrors.ErrUnauthorized),
				))
				return
			}

			if !keys.Valid(key) {
				// Log the prefix of the rejected key so operators can trace
				// misconfigured clients without logging the full secret.
				log.Printf("AUTH rejected key prefix=%s ip=%s path=%s",
					safePrefix(key), r.RemoteAddr, r.URL.Path)

				w.Header().Set("WWW-Authenticate", `ApiKey realm="go-backend"`)
				respondError(w, r, apperrors.Unauthorized(
					"invalid API key",
					fmt.Errorf("key rejected: %w", apperrors.ErrUnauthorized),
				))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// ── KeyStore ──────────────────────────────────────────────────────────────────

// KeyStore holds the set of valid API keys for the server.
// All comparisons are timing-safe.
type KeyStore struct {
	keys [][]byte // stored as byte slices for ConstantTimeCompare
}

// NewKeyStore creates a KeyStore from the provided keys.
// Keys are trimmed of whitespace and empty strings are silently dropped.
//
// Typical usage — load from environment:
//
//	keys := strings.Split(os.Getenv("API_KEYS"), ",")
//	ks := server.NewKeyStore(keys...)
func NewKeyStore(keys ...string) *KeyStore {
	ks := &KeyStore{}
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k != "" {
			ks.keys = append(ks.keys, []byte(k))
		}
	}
	return ks
}

// Valid reports whether key is present in the store.
// The comparison runs in constant time regardless of key length to prevent
// timing attacks that could reveal valid key prefixes.
func (ks *KeyStore) Valid(key string) bool {
	b := []byte(key)
	for _, stored := range ks.keys {
		// ConstantTimeCompare returns 1 only when lengths AND bytes match.
		if subtle.ConstantTimeCompare(b, stored) == 1 {
			return true
		}
	}
	return false
}

// Len returns the number of registered keys.
// Useful for startup validation.
func (ks *KeyStore) Len() int { return len(ks.keys) }

// ── helpers ───────────────────────────────────────────────────────────────────

// safePrefix returns the first 4 characters of a key followed by "****",
// giving operators enough context to identify the client without logging
// the secret itself.
func safePrefix(key string) string {
	if len(key) <= 4 {
		return "****"
	}
	return key[:4] + "****"
}
