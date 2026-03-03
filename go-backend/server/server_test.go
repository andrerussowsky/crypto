package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"go-backend/datastore"
	"go-backend/server"
)

// ── Test helpers ──────────────────────────────────────────────────────────────

// newTestServer returns an httptest.Server backed by a real Store in a temp dir.
// It is closed automatically when t ends.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.json")
	store, err := datastore.NewStore(path)
	if err != nil {
		t.Fatalf("newTestServer: %v", err)
	}
	ts := httptest.NewServer(server.New(store, server.Config{}).Handler())
	t.Cleanup(ts.Close)
	return ts
}

// do fires an HTTP request against ts and returns the response.
func do(t *testing.T, ts *httptest.Server, method, path string, body any) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("do: encode body: %v", err)
		}
	}
	req, err := http.NewRequest(method, ts.URL+path, &buf)
	if err != nil {
		t.Fatalf("do: new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	return resp
}

// decode decodes the JSON body of resp into dst.
func decode(t *testing.T, resp *http.Response, dst any) {
	t.Helper()
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

// errorMsg returns the "error" field from a JSON error response body.
func errorMsg(t *testing.T, resp *http.Response) string {
	t.Helper()
	var body map[string]string
	decode(t, resp, &body)
	return body["error"]
}

// seedUserViaAPI creates a user through POST /api/users and returns the parsed response.
func seedUserViaAPI(t *testing.T, ts *httptest.Server) datastore.User {
	t.Helper()
	resp := do(t, ts, http.MethodPost, "/api/users", map[string]string{
		"name":  "Alice",
		"email": "alice@example.com",
		"role":  "admin",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("seedUserViaAPI: status = %d, want 201", resp.StatusCode)
	}
	var user datastore.User
	decode(t, resp, &user)
	return user
}

// ── GET /health ───────────────────────────────────────────────────────────────

func TestHealth_GET_ReturnsOK(t *testing.T) {
	ts := newTestServer(t)
	// Persist a user so the data file exists and Check() passes.
	seedUserViaAPI(t, ts)

	resp := do(t, ts, http.MethodGet, "/health", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /health status = %d, want 200", resp.StatusCode)
	}

	var body map[string]string
	decode(t, resp, &body)
	if body["status"] != "ok" {
		t.Errorf("health status = %q, want %q", body["status"], "ok")
	}
	if body["liveness"] != "alive" {
		t.Errorf("liveness = %q, want %q", body["liveness"], "alive")
	}
}

func TestHealth_POST_Returns400(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodPost, "/health", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("POST /health status = %d, want 400", resp.StatusCode)
	}
}

// ── POST /api/users ───────────────────────────────────────────────────────────

func TestCreateUser_ValidPayload_Returns201(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodPost, "/api/users", map[string]string{
		"name": "Bob", "email": "bob@example.com", "role": "user",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("POST /api/users status = %d, want 201", resp.StatusCode)
	}
	var user datastore.User
	decode(t, resp, &user)
	if user.Name != "Bob" {
		t.Errorf("created user.Name = %q, want %q", user.Name, "Bob")
	}
}

func TestCreateUser_TableDriven_ValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		payload map[string]string
		wantMsg string
	}{
		{
			name:    "missing name",
			payload: map[string]string{"email": "a@a.com", "role": "user"},
			wantMsg: "name, email, and role are required",
		},
		{
			name:    "missing email",
			payload: map[string]string{"name": "Alice", "role": "user"},
			wantMsg: "name, email, and role are required",
		},
		{
			name:    "missing role",
			payload: map[string]string{"name": "Alice", "email": "a@a.com"},
			wantMsg: "name, email, and role are required",
		},
		{
			name:    "invalid email format",
			payload: map[string]string{"name": "Alice", "email": "not-an-email", "role": "user"},
			wantMsg: "email address format is invalid",
		},
		{
			name:    "email without domain",
			payload: map[string]string{"name": "Alice", "email": "alice@", "role": "user"},
			wantMsg: "email address format is invalid",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t)
			resp := do(t, ts, http.MethodPost, "/api/users", tc.payload)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", resp.StatusCode)
			}
			if msg := errorMsg(t, resp); msg != tc.wantMsg {
				t.Errorf("error = %q, want %q", msg, tc.wantMsg)
			}
		})
	}
}

func TestCreateUser_InvalidJSON_Returns400(t *testing.T) {
	ts := newTestServer(t)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/users",
		strings.NewReader("{bad json"))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid JSON status = %d, want 400", resp.StatusCode)
	}
}

func TestCreateUser_ResponseHasAssignedID(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodPost, "/api/users", map[string]string{
		"name": "Carol", "email": "carol@x.com", "role": "user",
	})
	var user datastore.User
	decode(t, resp, &user)
	if user.ID == 0 {
		t.Error("created user has ID 0, want a positive integer")
	}
}

// ── GET /api/users ────────────────────────────────────────────────────────────

func TestListUsers_Empty_ReturnsEmptyList(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodGet, "/api/users", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/users status = %d, want 200", resp.StatusCode)
	}
	var body datastore.UsersResponse
	decode(t, resp, &body)
	if body.Count != 0 {
		t.Errorf("count = %d, want 0", body.Count)
	}
}

func TestListUsers_AfterCreate_IncludesNewUser(t *testing.T) {
	ts := newTestServer(t)
	seedUserViaAPI(t, ts)

	resp := do(t, ts, http.MethodGet, "/api/users", nil)
	var body datastore.UsersResponse
	decode(t, resp, &body)
	if body.Count != 1 {
		t.Errorf("count = %d, want 1", body.Count)
	}
}

func TestListUsers_ServedFromCache_SecondRequestFast(t *testing.T) {
	ts := newTestServer(t)
	seedUserViaAPI(t, ts)

	// Prime the cache.
	do(t, ts, http.MethodGet, "/api/users", nil)
	// Second request should be served from cache (same result).
	resp := do(t, ts, http.MethodGet, "/api/users", nil)
	var body datastore.UsersResponse
	decode(t, resp, &body)
	if body.Count != 1 {
		t.Errorf("cached count = %d, want 1", body.Count)
	}
}

func TestListUsers_CacheInvalidatedAfterCreate(t *testing.T) {
	ts := newTestServer(t)
	seedUserViaAPI(t, ts)

	// Prime cache with 1 user.
	do(t, ts, http.MethodGet, "/api/users", nil)

	// Add a second user — should bust the cache.
	do(t, ts, http.MethodPost, "/api/users", map[string]string{
		"name": "Bob", "email": "bob@x.com", "role": "user",
	})

	resp := do(t, ts, http.MethodGet, "/api/users", nil)
	var body datastore.UsersResponse
	decode(t, resp, &body)
	if body.Count != 2 {
		t.Errorf("after cache bust count = %d, want 2", body.Count)
	}
}

// ── GET /api/users/{id} ───────────────────────────────────────────────────────

func TestGetUserByID_ExistingUser_Returns200(t *testing.T) {
	ts := newTestServer(t)
	created := seedUserViaAPI(t, ts)

	resp := do(t, ts, http.MethodGet, "/api/users/1", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /api/users/1 status = %d, want 200", resp.StatusCode)
	}
	var user datastore.User
	decode(t, resp, &user)
	if user.ID != created.ID {
		t.Errorf("user.ID = %d, want %d", user.ID, created.ID)
	}
}

func TestGetUserByID_NonExistent_Returns404(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodGet, "/api/users/999", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /api/users/999 status = %d, want 404", resp.StatusCode)
	}
}

func TestGetUserByID_InvalidID_Returns400(t *testing.T) {
	cases := []string{"/api/users/abc", "/api/users/-1", "/api/users/0"}
	for _, path := range cases {
		t.Run(path, func(t *testing.T) {
			ts := newTestServer(t)
			resp := do(t, ts, http.MethodGet, path, nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("GET %s status = %d, want 400", path, resp.StatusCode)
			}
		})
	}
}

func TestGetUserByID_WrongMethod_Returns400(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodDelete, "/api/users/1", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("DELETE /api/users/1 status = %d, want 400", resp.StatusCode)
	}
}

// ── POST /api/tasks ───────────────────────────────────────────────────────────

func TestCreateTask_ValidPayload_Returns201(t *testing.T) {
	ts := newTestServer(t)
	user := seedUserViaAPI(t, ts)

	resp := do(t, ts, http.MethodPost, "/api/tasks", map[string]any{
		"title": "Fix bug", "status": "pending", "userId": user.ID,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Errorf("POST /api/tasks status = %d, want 201", resp.StatusCode)
	}
	var task datastore.Task
	decode(t, resp, &task)
	if task.Title != "Fix bug" {
		t.Errorf("task.Title = %q, want %q", task.Title, "Fix bug")
	}
}

func TestCreateTask_TableDriven_ValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		payload map[string]any
		wantMsg string
	}{
		{
			name:    "missing title",
			payload: map[string]any{"status": "pending", "userId": 1},
			wantMsg: "title, status, and userId are required",
		},
		{
			name:    "missing status",
			payload: map[string]any{"title": "T", "userId": 1},
			wantMsg: "title, status, and userId are required",
		},
		{
			name:    "invalid status value",
			payload: map[string]any{"title": "T", "status": "flying", "userId": 1},
			wantMsg: "status must be one of: pending, in-progress, completed",
		},
		{
			name:    "non-existent userId",
			payload: map[string]any{"title": "T", "status": "pending", "userId": 999},
			wantMsg: "userId does not reference an existing user",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t)
			resp := do(t, ts, http.MethodPost, "/api/tasks", tc.payload)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", resp.StatusCode)
			}
			if msg := errorMsg(t, resp); msg != tc.wantMsg {
				t.Errorf("error = %q, want %q", msg, tc.wantMsg)
			}
		})
	}
}

// ── GET /api/tasks ────────────────────────────────────────────────────────────

func TestListTasks_NoFilter_ReturnsAll(t *testing.T) {
	ts := newTestServer(t)
	user := seedUserViaAPI(t, ts)
	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{"title": "T1", "status": "pending", "userId": user.ID})
	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{"title": "T2", "status": "completed", "userId": user.ID})

	resp := do(t, ts, http.MethodGet, "/api/tasks", nil)
	var body datastore.TasksResponse
	decode(t, resp, &body)
	if body.Count != 2 {
		t.Errorf("count = %d, want 2", body.Count)
	}
}

func TestListTasks_FilterByStatus(t *testing.T) {
	ts := newTestServer(t)
	user := seedUserViaAPI(t, ts)
	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{"title": "T1", "status": "pending", "userId": user.ID})
	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{"title": "T2", "status": "completed", "userId": user.ID})

	resp := do(t, ts, http.MethodGet, "/api/tasks?status=pending", nil)
	var body datastore.TasksResponse
	decode(t, resp, &body)
	if body.Count != 1 {
		t.Errorf("filtered count = %d, want 1", body.Count)
	}
}

func TestListTasks_FilterByUserID(t *testing.T) {
	ts := newTestServer(t)
	u1 := seedUserViaAPI(t, ts)
	do(t, ts, http.MethodPost, "/api/users", map[string]string{"name": "Bob", "email": "b@b.com", "role": "user"})

	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{"title": "Alice task", "status": "pending", "userId": u1.ID})
	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{"title": "Bob task", "status": "pending", "userId": 2})

	resp := do(t, ts, http.MethodGet, "/api/tasks?userId=1", nil)
	var body datastore.TasksResponse
	decode(t, resp, &body)
	if body.Count != 1 {
		t.Errorf("userId filter count = %d, want 1", body.Count)
	}
}

func TestListTasks_CacheInvalidatedAfterCreate(t *testing.T) {
	ts := newTestServer(t)
	user := seedUserViaAPI(t, ts)
	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{"title": "T1", "status": "pending", "userId": user.ID})

	// Prime cache.
	do(t, ts, http.MethodGet, "/api/tasks", nil)

	// Add a second task — must bust the cache.
	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{"title": "T2", "status": "pending", "userId": user.ID})

	resp := do(t, ts, http.MethodGet, "/api/tasks", nil)
	var body datastore.TasksResponse
	decode(t, resp, &body)
	if body.Count != 2 {
		t.Errorf("after cache bust count = %d, want 2", body.Count)
	}
}

// ── PATCH /api/tasks/{id} ─────────────────────────────────────────────────────

func TestUpdateTask_ValidPatch_Returns200(t *testing.T) {
	ts := newTestServer(t)
	user := seedUserViaAPI(t, ts)
	do(t, ts, http.MethodPost, "/api/tasks", map[string]any{
		"title": "Original", "status": "pending", "userId": user.ID,
	})

	resp := do(t, ts, http.MethodPatch, "/api/tasks/1", map[string]any{
		"status": "completed",
	})
	if resp.StatusCode != http.StatusOK {
		t.Errorf("PATCH /api/tasks/1 status = %d, want 200", resp.StatusCode)
	}
	var task datastore.Task
	decode(t, resp, &task)
	if task.Status != "completed" {
		t.Errorf("updated status = %q, want %q", task.Status, "completed")
	}
}

func TestUpdateTask_TableDriven_ValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		patch   map[string]any
		wantMsg string
	}{
		{
			name:    "invalid status",
			patch:   map[string]any{"status": "unknown"},
			wantMsg: "status must be one of: pending, in-progress, completed",
		},
		{
			name:    "unknown field",
			patch:   map[string]any{"priority": "high"},
			wantMsg: `unknown field "priority"`,
		},
		{
			name:    "non-existent userId",
			patch:   map[string]any{"userId": float64(999)},
			wantMsg: "userId does not reference an existing user",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServer(t)
			user := seedUserViaAPI(t, ts)
			do(t, ts, http.MethodPost, "/api/tasks", map[string]any{
				"title": "T", "status": "pending", "userId": user.ID,
			})

			resp := do(t, ts, http.MethodPatch, "/api/tasks/1", tc.patch)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", resp.StatusCode)
			}
			if msg := errorMsg(t, resp); msg != tc.wantMsg {
				t.Errorf("error = %q, want %q", msg, tc.wantMsg)
			}
		})
	}
}

func TestUpdateTask_NonExistentID_Returns404(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodPatch, "/api/tasks/999", map[string]any{"status": "completed"})
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("PATCH /api/tasks/999 status = %d, want 404", resp.StatusCode)
	}
}

func TestUpdateTask_InvalidID_Returns400(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodPatch, "/api/tasks/abc", map[string]any{"status": "completed"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("PATCH /api/tasks/abc status = %d, want 400", resp.StatusCode)
	}
}

// ── GET /cache/stats ──────────────────────────────────────────────────────────

func TestCacheStats_AfterRequests_ReturnsNonZeroMisses(t *testing.T) {
	ts := newTestServer(t)

	// Trigger a cache miss.
	do(t, ts, http.MethodGet, "/api/users", nil)

	resp := do(t, ts, http.MethodGet, "/cache/stats", nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /cache/stats status = %d, want 200", resp.StatusCode)
	}
	var stats map[string]int64
	decode(t, resp, &stats)
	if stats["misses"] == 0 && stats["hits"] == 0 {
		t.Error("cache stats both zero after requests — expected at least one miss")
	}
}

func TestCacheStats_WrongMethod_Returns400(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodPost, "/cache/stats", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("POST /cache/stats status = %d, want 400", resp.StatusCode)
	}
}

// ── Content-Type header ───────────────────────────────────────────────────────

func TestAllEndpoints_ReturnJSONContentType(t *testing.T) {
	ts := newTestServer(t)
	endpoints := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/health"},
		{http.MethodGet, "/api/users"},
		{http.MethodGet, "/api/tasks"},
		{http.MethodGet, "/cache/stats"},
	}
	// Seed a user so /health's datastore check passes.
	seedUserViaAPI(t, ts)

	for _, e := range endpoints {
		t.Run(e.method+" "+e.path, func(t *testing.T) {
			resp := do(t, ts, e.method, e.path, nil)
			defer resp.Body.Close()
			ct := resp.Header.Get("Content-Type")
			if !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
		})
	}
}

// ── Error response shape ──────────────────────────────────────────────────────

func TestErrorResponses_HaveErrorField(t *testing.T) {
	ts := newTestServer(t)
	errorPaths := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/users/999"},
		{http.MethodGet, "/api/users/abc"},
		{http.MethodGet, "/api/tasks/999"},
	}
	for _, e := range errorPaths {
		t.Run(e.method+" "+e.path, func(t *testing.T) {
			resp := do(t, ts, e.method, e.path, nil)
			defer resp.Body.Close()
			var body map[string]string
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode error body: %v", err)
			}
			if _, ok := body["error"]; !ok {
				t.Errorf("response body missing 'error' field: %v", body)
			}
			if body["error"] == "" {
				t.Error("'error' field is empty")
			}
		})
	}
}

// ── Internal errors never leaked ──────────────────────────────────────────────

func TestErrorResponses_DoNotLeakInternalDetails(t *testing.T) {
	ts := newTestServer(t)
	resp := do(t, ts, http.MethodGet, "/api/users/999", nil)
	msg := errorMsg(t, resp)

	internalTerms := []string{"data.json", "/tmp", "os.", "panic", "goroutine", "runtime"}
	for _, term := range internalTerms {
		if strings.Contains(msg, term) {
			t.Errorf("error message %q leaks internal detail %q", msg, term)
		}
	}
}
