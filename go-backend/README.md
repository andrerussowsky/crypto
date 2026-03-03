# go-backend

A production-quality HTTP API server written in Go. Serves Users and Tasks over a JSON REST API, backed by a JSON file for persistence and an in-memory TTL cache for read performance.

---

## Table of contents

- [Quick start](#quick-start)
- [Configuration](#configuration)
- [Project structure](#project-structure)
- [API reference](#api-reference)
- [Design decisions](#design-decisions)
- [Testing](#testing)
- [Development guide](#development-guide)

---

## Quick start

**Requirements:** Go 1.22 or higher.

```bash
# 1. Clone and enter the directory
cd go-backend

# 2. Download dependencies (none beyond stdlib currently)
go mod tidy

# 3. Run
go run .

# 4. Verify
curl http://localhost:8080/health
```

The server starts on port **8080** by default.

---

## Configuration

All configuration is via environment variables — no config files required.

| Variable | Default | Description |
|----------|---------|-------------|
| `PORT` | `8080` | TCP port the server listens on |

```bash
PORT=9090 go run .
```

The data file is always written to `data.json` in the working directory. On first run it is created automatically if it does not exist.

---

## Project structure

```
go-backend/
├── main.go                  # Entrypoint – wires store → server → http.ListenAndServe
│
├── apperrors/
│   ├── apperrors.go         # AppError type, sentinel errors, constructors
│   └── apperrors_test.go
│
├── cache/
│   ├── cache.go             # In-memory TTL cache with atomic hit/miss counters
│   └── cache_test.go
│
├── datastore/
│   ├── models.go            # Domain types: User, Task, response envelopes
│   ├── store.go             # Thread-safe JSON-backed Store
│   └── store_test.go
│
└── server/
    ├── handlers.go          # HTTP handlers, routing, validation
    ├── middleware.go        # Logging, JSON validation, error response helpers
    └── server_test.go
```

Each package has a single, well-defined responsibility. No package imports from `server/`; the dependency graph is strictly:

```
main → server → datastore, cache, apperrors
              → apperrors
       datastore → apperrors
       cache     (no internal deps)
       apperrors (no internal deps)
```

---

## API reference

All endpoints accept and return `application/json`. Error responses always include an `"error"` string field.

### Health

#### `GET /health`

Returns service liveness, readiness, and data store accessibility.

```json
{
  "status":    "ok",
  "version":   "1.0.0",
  "readiness": "ready",
  "liveness":  "alive",
  "dataStore": "accessible"
}
```

| `readiness` value | Meaning |
|---|---|
| `ready` | Data file is readable |
| `not ready` | Data file missing or unreadable |

---

### Users

#### `GET /api/users`

Returns all users. Response is served from cache (5-minute TTL) after the first request.

```json
{
  "users": [
    { "id": 1, "name": "Alice", "email": "alice@example.com", "role": "admin" }
  ],
  "count": 1
}
```

---

#### `POST /api/users`

Creates a new user. All fields are required.

**Request body:**
```json
{ "name": "Alice", "email": "alice@example.com", "role": "admin" }
```

**Validation rules:**
- `name`, `email`, `role` — all required, non-empty
- `email` — must match `^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`

**Responses:**

| Status | Meaning |
|--------|---------|
| `201 Created` | User created; body contains the new user with assigned `id` |
| `400 Bad Request` | Missing field or invalid email format |
| `413 Request Entity Too Large` | Body exceeds 1 MB |

---

#### `GET /api/users/{id}`

Returns a single user by numeric ID.

**Responses:**

| Status | Meaning |
|--------|---------|
| `200 OK` | User found |
| `400 Bad Request` | `id` is not a positive integer |
| `404 Not Found` | No user with that ID |

---

### Tasks

#### `GET /api/tasks`

Returns tasks. Supports optional query-string filters that can be combined.

| Query param | Type | Description |
|-------------|------|-------------|
| `status` | `string` | Filter by status: `pending`, `in-progress`, `completed` |
| `userId` | `integer` | Filter by owning user ID |

```json
{
  "tasks": [
    { "id": 1, "title": "Fix bug", "status": "pending", "userId": 1 }
  ],
  "count": 1
}
```

Results are cached per unique `(status, userId)` combination. Cache is invalidated whenever a task is created or updated.

---

#### `POST /api/tasks`

Creates a new task.

**Request body:**
```json
{ "title": "Fix bug", "status": "pending", "userId": 1 }
```

**Validation rules:**
- `title`, `status`, `userId` — all required
- `status` — must be one of `pending`, `in-progress`, `completed`
- `userId` — must reference an existing user

**Responses:**

| Status | Meaning |
|--------|---------|
| `201 Created` | Task created; body contains the new task with assigned `id` |
| `400 Bad Request` | Missing field, invalid status, or unknown `userId` |

---

#### `PATCH /api/tasks/{id}` · `PUT /api/tasks/{id}`

Partially or fully updates a task. Only the fields included in the request body are changed.

**Request body (all fields optional):**
```json
{ "title": "New title", "status": "completed", "userId": 2 }
```

**Validation rules:**
- `status` — if present, must be one of `pending`, `in-progress`, `completed`
- `userId` — if present, must reference an existing user
- Unknown fields cause a `400` response

**Responses:**

| Status | Meaning |
|--------|---------|
| `200 OK` | Task updated; body contains the updated task |
| `400 Bad Request` | Invalid field value or unknown field |
| `404 Not Found` | No task with that ID |

---

### Diagnostics

#### `GET /cache/stats`

Returns cumulative cache hit and miss counts since the server started.

```json
{ "hits": 14, "misses": 3 }
```

---

## Design decisions

### Why a hand-rolled JSON file store instead of a database?

The store is intentionally simple to keep the project self-contained and dependency-free. The `Store` type uses a `sync.RWMutex` to make concurrent reads cheap (read-lock only), and a write-lock + file-write pattern that releases the lock before doing I/O — avoiding a deadlock that would occur if the lock were held across `os.Create`.

Swapping in a real database (SQLite, Postgres) requires only implementing the same method set on a new type and passing it to `server.New`.

### Why a custom error type (`apperrors.AppError`) instead of plain errors?

HTTP handlers need two different things from an error:
1. A **client-safe message** to include in the JSON response body.
2. **Full internal context** (file paths, IDs, wrapped OS errors) for the server log.

`AppError` carries both in a single value. The `respondError` helper in `server/middleware.go` extracts the right piece for each audience using `errors.As`, so no handler ever has to make that judgment manually. Sentinel errors (`ErrNotFound`, `ErrInvalidInput`, `ErrStorageFailure`) allow callers to use `errors.Is` for programmatic checks without string matching.

### Why TTL cache with `InvalidatePrefix` instead of per-key invalidation?

Task list results are cached under composite keys like `"tasks:pending:1"` — one entry per unique `(status, userId)` filter combination. When a task is created or updated, any of those cached combinations could be stale. Rather than tracking which keys exist and invalidating each one, `InvalidatePrefix("tasks:")` removes all task variants in a single lock acquisition. User list results use a single key `"users"` and are invalidated directly.

### Why `sync/atomic` counters in the cache?

The `Cache.Get` method holds only an `RLock` (shared read lock) to allow high concurrency. Incrementing `hits` and `misses` under an `RLock` would be a data race because writes require exclusive access. Using `atomic.Int64` removes the need to promote to a write lock just for a counter, keeping the hot read path lock-contention-free.

### Error boundary: internal details never reach the client

`respondError` differentiates between `*AppError` (controlled, safe to surface) and any other error type (unexpected, logged and replaced with a generic `"an unexpected error occurred"` message). This means file paths, internal IDs, and Go runtime details can never appear in API responses regardless of how they propagate up the call stack.

---

## Testing

```bash
# Run all tests
go test ./...

# Run with race detector (recommended before merging)
go test ./... -race

# Run with coverage report
go test ./... -coverprofile=coverage.out
go tool cover -html=coverage.out   # opens browser

# Run a specific package
go test ./datastore/... -v
go test ./server/... -v -run TestCreateUser
```

**Test strategy:**

| Layer | Approach | File |
|-------|----------|------|
| `apperrors` | Unit — every exported symbol | `apperrors/apperrors_test.go` |
| `cache` | Unit — TTL, atomics, prefix bust | `cache/cache_test.go` |
| `datastore` | Unit — CRUD, filters, persistence, concurrency | `datastore/store_test.go` |
| `server` | Integration — real `httptest.Server`, all endpoints | `server/server_test.go` |

Integration tests use `httptest.NewServer` with a real `Store` backed by `t.TempDir()` — no mocking, no external dependencies. Each test gets its own isolated store so tests can run in parallel without interference.

Estimated coverage: **≥ 78%** across all packages (≥ 70% required).

---

## Development guide

```bash
# Format code (required before committing)
gofmt -w .

# Vet for common mistakes
go vet ./...

# Run tests with race detector
go test ./... -race

# Build a binary
go build -o go-backend .
./go-backend
```
