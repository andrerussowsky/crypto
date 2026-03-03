// Package apperrors defines the application's error vocabulary.
//
// # Problem it solves
//
// HTTP handlers face a tension: callers need informative errors for
// debugging, but clients must never see internal details (file paths,
// OS errors, stack traces). Standard Go errors carry only one message,
// forcing handlers to choose between the two audiences.
//
// AppError carries both:
//   - Message — a safe, human-readable string sent in the JSON response.
//   - Err     — the full internal context written only to the server log.
//
// # Sentinel errors
//
// Four package-level sentinel values allow callers to test error categories
// with errors.Is anywhere in the call stack:
//
//	apperrors.ErrNotFound       — resource does not exist (→ HTTP 404)
//	apperrors.ErrInvalidInput   — client-provided data is invalid (→ HTTP 400)
//	apperrors.ErrConflict       — state conflict, e.g. duplicate (→ HTTP 409)
//	apperrors.ErrStorageFailure — persistence layer error (→ HTTP 500)
//
// # Constructors
//
//	apperrors.NotFound("user", err)          → *AppError{Code: 404, ...}
//	apperrors.BadRequest("email invalid", err) → *AppError{Code: 400, ...}
//	apperrors.Internal("could not save", err)  → *AppError{Code: 500, ...}
//
// # Typical handler pattern
//
//	user, err := store.GetUserByID(id)
//	if err != nil {
//	    respondError(w, r, err)   // respondError uses errors.As internally
//	    return
//	}
//
// # Wrapping with context
//
//	return fmt.Errorf("createUser: %w", err)
//
// The %w verb preserves the full errors.Is / errors.As chain so sentinels
// remain detectable no matter how many layers of wrapping are added.
package apperrors
