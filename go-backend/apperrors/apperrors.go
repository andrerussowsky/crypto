// Package apperrors defines the application's error vocabulary.
//
// It establishes a clear boundary between:
//   - Internal errors (logged with full context, never sent to clients)
//   - Client errors (safe to expose, carry an HTTP status code)
//
// Usage pattern:
//
//	if err := store.AddUser(u); err != nil {
//	    return fmt.Errorf("createUser: %w", err)
//	}
package apperrors

import (
	"errors"
	"fmt"
	"net/http"
)

// ── Sentinel errors ───────────────────────────────────────────────────────────
// Use errors.Is() to test for these throughout the codebase.

var (
	ErrNotFound       = errors.New("resource not found")
	ErrInvalidInput   = errors.New("invalid input")
	ErrConflict       = errors.New("resource conflict")
	ErrStorageFailure = errors.New("storage failure")
	ErrUnauthorized   = errors.New("unauthorized")
	ErrRateLimited    = errors.New("rate limited")
)

// ── AppError ──────────────────────────────────────────────────────────────────

// AppError is an error that carries an HTTP status code and a client-safe
// message. Internal details (e.g. file paths, SQL errors) are kept in Err and
// only written to the server log — never sent to API clients.
type AppError struct {
	// Code is the HTTP status code to return to the client.
	Code int
	// Message is the safe, human-readable explanation sent in the JSON response.
	Message string
	// Err is the underlying error used for server-side logging and errors.Is checks.
	Err error
}

// Error implements the error interface.
// It includes the internal Err detail so log output is fully diagnostic,
// while the client-safe Message field is what respondError sends over the wire.
func (e *AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Err)
	}
	return e.Message
}

// Unwrap allows errors.Is / errors.As to traverse the chain.
func (e *AppError) Unwrap() error { return e.Err }

// ── Constructors ──────────────────────────────────────────────────────────────

// NotFound wraps err as a 404 AppError with a safe client message.
func NotFound(resource string, err error) *AppError {
	return &AppError{
		Code:    http.StatusNotFound,
		Message: resource + " not found",
		Err:     fmt.Errorf("%w: %w", ErrNotFound, err),
	}
}

// BadRequest wraps err as a 400 AppError. message is shown directly to the client.
func BadRequest(message string, err error) *AppError {
	return &AppError{
		Code:    http.StatusBadRequest,
		Message: message,
		Err:     fmt.Errorf("%w: %w", ErrInvalidInput, err),
	}
}

// Internal wraps err as a 500 AppError. safeMessage is shown to the client;
// err (with full context) is only written to the server log.
func Internal(safeMessage string, err error) *AppError {
	return &AppError{
		Code:    http.StatusInternalServerError,
		Message: safeMessage,
		Err:     fmt.Errorf("%w: %w", ErrStorageFailure, err),
	}
}

// ── Helper ────────────────────────────────────────────────────────────────────

// HTTPCode extracts the HTTP status code from err if it is an *AppError,
// otherwise returns 500.
func HTTPCode(err error) int {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return http.StatusInternalServerError
}

// ClientMessage extracts the safe client message from err if it is an
// *AppError, otherwise returns a generic fallback.
func ClientMessage(err error) string {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae.Message
	}
	return "an unexpected error occurred"
}

// Unauthorized constructs a 401 AppError. realm is included in the
// WWW-Authenticate header set by authMiddleware; message is sent to the client.
func Unauthorized(message string, err error) *AppError {
	return &AppError{
		Code:    http.StatusUnauthorized,
		Message: message,
		Err:     fmt.Errorf("%w: %w", ErrUnauthorized, err),
	}
}

// TooManyRequests constructs a 429 AppError used by the rate-limit middleware.
func TooManyRequests(message string, err error) *AppError {
	return &AppError{
		Code:    http.StatusTooManyRequests,
		Message: message,
		Err:     fmt.Errorf("%w: %w", ErrRateLimited, err),
	}
}
