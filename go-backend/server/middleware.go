// Package server wires together HTTP routing, middleware, and handler logic.
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go-backend/apperrors"
	"io"
	"log"
	"net/http"
	"time"
)

// responseRecorder wraps http.ResponseWriter to capture the status code written
// by a handler, so the logging middleware can include it in its output.
type responseRecorder struct {
	http.ResponseWriter
	statusCode int
}

func (r *responseRecorder) WriteHeader(code int) {
	r.statusCode = code
	r.ResponseWriter.WriteHeader(code)
}

// loggingMiddleware logs method, path, response status, and elapsed time for
// every request. Internal 5xx errors are logged at ERROR level so they stand
// out in production log streams.
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &responseRecorder{ResponseWriter: w, statusCode: http.StatusOK}

		next.ServeHTTP(rec, r)

		duration := time.Since(start)
		if rec.statusCode >= 500 {
			log.Printf("ERROR %s %s status=%d duration=%s", r.Method, r.URL.Path, rec.statusCode, duration)
		} else {
			log.Printf("INFO  %s %s status=%d duration=%s", r.Method, r.URL.Path, rec.statusCode, duration)
		}
	})
}

// maxRequestBodyBytes is the upper bound for any JSON request body (1 MiB).
const maxRequestBodyBytes = 1 << 20

// validateJSONMiddleware enforces the size limit and ensures the body is valid
// JSON. It buffers the body so downstream handlers can decode it normally.
func validateJSONMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)

		raw, err := io.ReadAll(r.Body)
		if err != nil {
			if err.Error() == "http: request body too large" {
				respondError(w, r, apperrors.BadRequest(
					"request body exceeds the 1 MB limit",
					fmt.Errorf("body too large: %w", apperrors.ErrInvalidInput),
				))
			} else {
				respondError(w, r, apperrors.BadRequest(
					"could not read request body",
					fmt.Errorf("io.ReadAll: %w", err),
				))
			}
			return
		}

		if !json.Valid(raw) {
			respondError(w, r, apperrors.BadRequest(
				"request body is not valid JSON",
				fmt.Errorf("json.Valid failed: %w", apperrors.ErrInvalidInput),
			))
			return
		}

		// Restore the body so the next handler can decode it as usual.
		r.Body = io.NopCloser(bytes.NewReader(raw))
		next.ServeHTTP(w, r)
	})
}

// ── Response helpers ──────────────────────────────────────────────────────────

// respondError writes the appropriate HTTP error response.
//
//   - If err is an *apperrors.AppError, its Code and Message are used directly.
//     The full internal error (with stack context) is logged server-side.
//   - Any other error type is treated as an unexpected 500 and its details are
//     never sent to the client.
func respondError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apperrors.AppError
	if errors.As(err, &ae) {
		// Log internal details — never sent to client.
		log.Printf("ERROR [%s %s] %s", r.Method, r.URL.Path, ae.Error())
		writeJSON(w, ae.Code, errorBody(ae.Message))
		return
	}

	// Unexpected error: hide details from the client.
	log.Printf("ERROR [%s %s] unexpected: %v", r.Method, r.URL.Path, err)
	writeJSON(w, http.StatusInternalServerError, errorBody("an unexpected error occurred"))
}

// writeJSON serialises v as JSON and writes it with the given status code.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Header is already sent; only logging is possible here.
		log.Printf("ERROR writeJSON encode: %v", err)
	}
}

// errorBody returns the standard JSON error envelope sent to clients.
func errorBody(msg string) map[string]string {
	return map[string]string{"error": msg}
}

// decodeJSON decodes the request body into dst, returning a *apperrors.AppError
// on failure so callers can pass it directly to respondError.
func decodeJSON(r *http.Request, dst any) error {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return apperrors.BadRequest(
				"request body is empty or truncated",
				fmt.Errorf("decode body: %w", err),
			)
		}
		return apperrors.BadRequest(
			"request body contains invalid JSON",
			fmt.Errorf("decode body: %w", err),
		)
	}
	return nil
}
