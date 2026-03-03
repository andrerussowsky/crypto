package apperrors_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"go-backend/apperrors"
)

// ── AppError.Error() ──────────────────────────────────────────────────────────

func TestAppError_Error_WithWrappedErr(t *testing.T) {
	inner := errors.New("disk full")
	ae := &apperrors.AppError{
		Code:    http.StatusInternalServerError,
		Message: "could not save data",
		Err:     inner,
	}
	got := ae.Error()
	if !strings.Contains(got, "could not save data") {
		t.Errorf("Error() = %q, want it to contain the message", got)
	}
	if !strings.Contains(got, "disk full") {
		t.Errorf("Error() = %q, want it to contain inner error text", got)
	}
}

func TestAppError_Error_WithoutWrappedErr(t *testing.T) {
	ae := &apperrors.AppError{
		Code:    http.StatusBadRequest,
		Message: "name is required",
	}
	if got := ae.Error(); got != "name is required" {
		t.Errorf("Error() = %q, want %q", got, "name is required")
	}
}

// ── Unwrap / errors.Is ────────────────────────────────────────────────────────

func TestAppError_Unwrap_AllowsErrorsIs(t *testing.T) {
	ae := apperrors.NotFound("user", errors.New("id 99"))
	if !errors.Is(ae, apperrors.ErrNotFound) {
		t.Error("errors.Is(NotFound result, ErrNotFound) = false, want true")
	}
}

func TestBadRequest_ErrorsIs_ErrInvalidInput(t *testing.T) {
	ae := apperrors.BadRequest("name required", errors.New("missing"))
	if !errors.Is(ae, apperrors.ErrInvalidInput) {
		t.Error("errors.Is(BadRequest result, ErrInvalidInput) = false, want true")
	}
}

func TestInternal_ErrorsIs_ErrStorageFailure(t *testing.T) {
	ae := apperrors.Internal("storage down", errors.New("timeout"))
	if !errors.Is(ae, apperrors.ErrStorageFailure) {
		t.Error("errors.Is(Internal result, ErrStorageFailure) = false, want true")
	}
}

// ── Constructor HTTP codes ────────────────────────────────────────────────────

func TestNotFound_ReturnsHTTP404(t *testing.T) {
	ae := apperrors.NotFound("task", errors.New("id 5"))
	if ae.Code != http.StatusNotFound {
		t.Errorf("NotFound().Code = %d, want %d", ae.Code, http.StatusNotFound)
	}
	if !strings.Contains(ae.Message, "not found") {
		t.Errorf("NotFound().Message = %q, want it to contain 'not found'", ae.Message)
	}
}

func TestBadRequest_ReturnsHTTP400(t *testing.T) {
	ae := apperrors.BadRequest("bad input", errors.New("reason"))
	if ae.Code != http.StatusBadRequest {
		t.Errorf("BadRequest().Code = %d, want %d", ae.Code, http.StatusBadRequest)
	}
}

func TestInternal_ReturnsHTTP500(t *testing.T) {
	ae := apperrors.Internal("internal error", errors.New("reason"))
	if ae.Code != http.StatusInternalServerError {
		t.Errorf("Internal().Code = %d, want %d", ae.Code, http.StatusInternalServerError)
	}
}

// ── HTTPCode helper ───────────────────────────────────────────────────────────

func TestHTTPCode_AppError(t *testing.T) {
	ae := apperrors.NotFound("user", errors.New("id 1"))
	if got := apperrors.HTTPCode(ae); got != http.StatusNotFound {
		t.Errorf("HTTPCode(AppError) = %d, want %d", got, http.StatusNotFound)
	}
}

func TestHTTPCode_PlainError_Returns500(t *testing.T) {
	if got := apperrors.HTTPCode(errors.New("unexpected")); got != http.StatusInternalServerError {
		t.Errorf("HTTPCode(plain error) = %d, want 500", got)
	}
}

// ── ClientMessage helper ──────────────────────────────────────────────────────

func TestClientMessage_AppError(t *testing.T) {
	ae := apperrors.BadRequest("email is invalid", errors.New("reason"))
	if got := apperrors.ClientMessage(ae); got != "email is invalid" {
		t.Errorf("ClientMessage(AppError) = %q, want %q", got, "email is invalid")
	}
}

func TestClientMessage_PlainError_ReturnsGenericFallback(t *testing.T) {
	got := apperrors.ClientMessage(errors.New("db panic"))
	if got != "an unexpected error occurred" {
		t.Errorf("ClientMessage(plain error) = %q, want generic fallback", got)
	}
}
