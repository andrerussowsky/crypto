// Package server implements the HTTP layer of go-backend.
//
// # API Overview
//
// The server exposes a JSON REST API over HTTP. Every response body is
// application/json. Error responses always carry an "error" string field:
//
//	{ "error": "user not found" }
//
// # Route Summary
//
//	GET  /health              — liveness + readiness probe
//	GET  /api/users           — list all users (cached)
//	POST /api/users           — create a user
//	GET  /api/users/{id}      — get user by ID
//	GET  /api/tasks           — list tasks (filterable, cached)
//	POST /api/tasks           — create a task
//	PUT  /api/tasks/{id}      — full update of a task
//	PATCH /api/tasks/{id}     — partial update of a task
//	GET  /cache/stats         — cache hit/miss counters
//
// # Middleware Pipeline
//
// Every request passes through the logging middleware, which records
// method, path, HTTP status, and elapsed time. POST requests to
// /api/users and /api/tasks additionally pass through the JSON validation
// middleware, which enforces a 1 MiB size limit and rejects malformed JSON
// before the request reaches the handler.
//
//	Request
//	  └─► loggingMiddleware
//	        └─► [validateJSONMiddleware]   (POST only)
//	              └─► handler
//	                    └─► respondError / writeJSON
//
// # Error Handling Contract
//
// Handlers never expose internal error details (file paths, stack traces,
// OS errors) to clients. The apperrors.AppError type carries two distinct
// payloads:
//
//   - Message — the client-safe string written into the JSON response.
//   - Err     — the full-context error written only to the server log.
//
// respondError uses errors.As to distinguish *AppError from unexpected
// errors. Unexpected errors always produce a generic 500 response.
//
// # Caching Strategy
//
// GET /api/users is cached under the key "users".
// GET /api/tasks is cached under composite keys "tasks:{status}:{userId}".
//
// Cache entries expire after 5 minutes. Writes (POST, PATCH, PUT) invalidate
// affected entries immediately:
//   - Creating a user invalidates "users".
//   - Creating or updating a task invalidates all "tasks:*" variants via
//     InvalidatePrefix.
//
// # Data Validation
//
// Users:
//   - name, email, role are all required and non-empty.
//   - email must match RFC-5321-style regex (compiled once at package init).
//
// Tasks:
//   - title, status, userId are all required.
//   - status must be one of: pending, in-progress, completed.
//   - userId must reference an existing user (checked against the store).
//
// PATCH /api/tasks/{id} accepts a subset of fields. Any unknown field name
// causes a 400 Bad Request so clients catch typos immediately.
package server
