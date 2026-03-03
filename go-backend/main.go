package main

import (
	"go-backend/datastore"
	"go-backend/server"
	"log"
	"net/http"
	"os"
	"strings"
)

const defaultPort = "8080"

func main() {
	port := envOr("PORT", defaultPort)

	store, err := datastore.NewStore("data.json")
	if err != nil {
		log.Fatalf("failed to initialise data store: %v", err)
	}

	// API_KEYS is a comma-separated list of valid API keys.
	// Example:  API_KEYS=secret-key-1,secret-key-2
	// When unset the server starts in unauthenticated dev mode and logs a warning.
	rawKeys := os.Getenv("API_KEYS")
	var keyStore *server.KeyStore
	if rawKeys == "" {
		log.Println("WARNING: API_KEYS is not set — server is running without authentication")
		keyStore = server.NewKeyStore() // empty = auth disabled
	} else {
		keyStore = server.NewKeyStore(strings.Split(rawKeys, ",")...)
		log.Printf("INFO: loaded %d API key(s)", keyStore.Len())
	}

	cfg := server.Config{
		Keys: keyStore,
		RateLimit: server.RateLimiterConfig{
			RequestsPerSecond: 10, // sustained rate
			Burst:             30, // allow short bursts
		},
	}

	srv := server.New(store, cfg)

	log.Printf("server listening on http://localhost:%s", port)
	if err := http.ListenAndServe(":"+port, srv.Handler()); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

// envOr returns the value of the environment variable key,
// or fallback if the variable is unset or empty.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
