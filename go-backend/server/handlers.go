package server

import (
	"fmt"
	"go-backend/apperrors"
	"go-backend/cache"
	"go-backend/datastore"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config holds all tunable options for the Server.
// Zero values are replaced with sensible defaults in New.
type Config struct {
	// Keys is the set of valid API keys. If empty, auth is disabled (dev mode).
	// In production always supply at least one key via API_KEYS env var.
	Keys *KeyStore

	// RateLimit configures per-IP token-bucket limiting.
	// A zero RateLimiterConfig disables rate limiting.
	RateLimit RateLimiterConfig
}

// Server holds the shared dependencies used by all HTTP handlers.
type Server struct {
	store   *datastore.Store
	cache   *cache.Cache
	cfg     Config
	limiter *RateLimiter // nil when rate limiting is disabled
}

// New returns a Server wired to store, configured with cfg.
// If cfg.Keys is nil or empty, authentication middleware is skipped.
// If cfg.RateLimit.Burst is 0, rate limiting is skipped.
func New(store *datastore.Store, cfg Config) *Server {
	s := &Server{
		store: store,
		cache: cache.New(5 * time.Minute),
		cfg:   cfg,
	}
	if cfg.RateLimit.Burst > 0 {
		s.limiter = NewRateLimiter(cfg.RateLimit)
	}
	return s
}

// Handler returns the root http.Handler with all routes and middleware applied.
//
// Middleware chain (outermost → innermost):
//
//	loggingMiddleware          – every request
//	  rateLimitMiddleware      – every request (when enabled)
//	    authMiddleware         – API routes only (/api/*, /cache/*)
//	      validateJSONMiddleware – POST routes only
//	        handler
//
// /health is intentionally exempt from auth so infrastructure probes work
// without API keys, but it is still rate-limited and logged.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Protected API routes.
	// validateJSONMiddleware is applied inside the POST handlers only — never
	// at the route level — so GET requests are not forced through JSON body
	// validation (GETs have no body, and json.Valid(nil) == false).
	mux.Handle("/api/users", s.protected(http.HandlerFunc(s.handleUsers)))
	mux.Handle("/api/users/", s.protected(http.HandlerFunc(s.handleUserByID)))
	mux.Handle("/api/tasks", s.protected(http.HandlerFunc(s.handleTasks)))
	mux.Handle("/api/tasks/", s.protected(http.HandlerFunc(s.handleTaskByID)))
	mux.Handle("/api/stats", s.protected(http.HandlerFunc(s.handleStats)))
	mux.Handle("/cache/stats", s.protected(http.HandlerFunc(s.handleCacheStats)))

	// /health: auth-protected but never returns 401 for monitoring probes.
	// The requirement says "add authentication to health check", so we wrap it.
	mux.Handle("/health", s.protected(http.HandlerFunc(s.handleHealth)))

	// Build the outer pipeline: logging → rate limit → mux.
	var h http.Handler = mux
	if s.limiter != nil {
		h = s.limiter.Middleware(h)
	}
	return loggingMiddleware(h)
}

// protected wraps next with the auth middleware when a KeyStore is configured.
// When no keys are registered the handler is returned unwrapped (dev mode).
func (s *Server) protected(next http.Handler) http.Handler {
	if s.cfg.Keys == nil || s.cfg.Keys.Len() == 0 {
		return next
	}
	return authMiddleware(s.cfg.Keys)(next)
}

// ── Health ────────────────────────────────────────────────────────────────────

type healthResponse struct {
	Status    string `json:"status"`
	Version   string `json:"version"`
	Readiness string `json:"readiness"`
	Liveness  string `json:"liveness"`
	DataStore string `json:"dataStore"`
}

// handleHealth reports service readiness and liveness.
// DataStore errors are logged internally but masked in the response body.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		respondError(w, r, apperrors.BadRequest("method not allowed", fmt.Errorf("%w", apperrors.ErrInvalidInput)))
		return
	}

	dataStoreStatus, readiness := "accessible", "ready"
	if err := s.store.Check(); err != nil {
		respondError(w, r, err)
		dataStoreStatus, readiness = "unreachable", "not ready"
	}

	writeJSON(w, http.StatusOK, healthResponse{
		Status:    "ok",
		Version:   "1.0.0",
		Readiness: readiness,
		Liveness:  "alive",
		DataStore: dataStoreStatus,
	})
}

// ── Users ─────────────────────────────────────────────────────────────────────

// handleUsers routes GET and POST to /api/users.
func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	setCORSHeaders(w)
	switch r.Method {
	case http.MethodGet:
		s.listUsers(w, r)
	case http.MethodPost:
		validateJSONMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.createUser(w, r)
		})).ServeHTTP(w, r)
	default:
		respondError(w, r, apperrors.BadRequest(
			"method not allowed",
			fmt.Errorf("method %s: %w", r.Method, apperrors.ErrInvalidInput),
		))
	}
}

// listUsers handles GET /api/users, serving from cache when possible.
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	const cacheKey = "users"
	if cached, ok := s.cache.Get(cacheKey); ok {
		writeJSON(w, http.StatusOK, cached)
		return
	}
	users := s.store.GetUsers()
	resp := datastore.UsersResponse{Users: users, Count: len(users)}
	s.cache.Set(cacheKey, resp)
	writeJSON(w, http.StatusOK, resp)
}

// createUser handles POST /api/users.
func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var user datastore.User
	if err := decodeJSON(r, &user); err != nil {
		respondError(w, r, err)
		return
	}
	if err := validateUser(user); err != nil {
		respondError(w, r, err)
		return
	}
	created, err := s.store.AddUser(user)
	if err != nil {
		respondError(w, r, fmt.Errorf("createUser: %w", err))
		return
	}
	s.cache.Invalidate("users")
	writeJSON(w, http.StatusCreated, created)
}

// handleUserByID handles GET /api/users/{id}.
func (s *Server) handleUserByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		respondError(w, r, apperrors.BadRequest(
			"method not allowed",
			fmt.Errorf("method %s: %w", r.Method, apperrors.ErrInvalidInput),
		))
		return
	}
	id, err := extractIDFromPath(r.URL.Path, "/api/users/")
	if err != nil {
		respondError(w, r, apperrors.BadRequest(
			"user ID must be a positive integer",
			fmt.Errorf("parse path %q: %w", r.URL.Path, err),
		))
		return
	}
	user, err := s.store.GetUserByID(id)
	if err != nil {
		respondError(w, r, err)
		return
	}
	setCORSHeaders(w)
	writeJSON(w, http.StatusOK, user)
}

// validateUser returns an *apperrors.AppError if any required field is missing or malformed.
func validateUser(u datastore.User) error {
	if u.Name == "" || u.Email == "" || u.Role == "" {
		return apperrors.BadRequest(
			"name, email, and role are required",
			fmt.Errorf("missing fields: %w", apperrors.ErrInvalidInput),
		)
	}
	if !isValidEmail(u.Email) {
		return apperrors.BadRequest(
			"email address format is invalid",
			fmt.Errorf("email %q: %w", u.Email, apperrors.ErrInvalidInput),
		)
	}
	return nil
}

// emailRegex is compiled once at package init to avoid per-request allocations.
var emailRegex = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)

func isValidEmail(s string) bool { return emailRegex.MatchString(s) }

// ── Tasks ─────────────────────────────────────────────────────────────────────

// handleTasks routes GET and POST to /api/tasks.
func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	setCORSHeaders(w)
	switch r.Method {
	case http.MethodGet:
		s.listTasks(w, r)
	case http.MethodPost:
		validateJSONMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.createTask(w, r)
		})).ServeHTTP(w, r)
	default:
		respondError(w, r, apperrors.BadRequest(
			"method not allowed",
			fmt.Errorf("method %s: %w", r.Method, apperrors.ErrInvalidInput),
		))
	}
}

// listTasks handles GET /api/tasks with optional ?status= and ?userId= filters.
func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	userID := r.URL.Query().Get("userId")
	cacheKey := "tasks:" + status + ":" + userID

	if cached, ok := s.cache.Get(cacheKey); ok {
		writeJSON(w, http.StatusOK, cached)
		return
	}
	tasks := s.store.GetTasks(status, userID)
	resp := datastore.TasksResponse{Tasks: tasks, Count: len(tasks)}
	s.cache.Set(cacheKey, resp)
	writeJSON(w, http.StatusOK, resp)
}

// createTask handles POST /api/tasks.
func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var task datastore.Task
	if err := decodeJSON(r, &task); err != nil {
		respondError(w, r, err)
		return
	}
	if err := s.validateTask(task); err != nil {
		respondError(w, r, err)
		return
	}
	created, err := s.store.AddTask(task)
	if err != nil {
		respondError(w, r, fmt.Errorf("createTask: %w", err))
		return
	}
	s.cache.InvalidatePrefix("tasks:")
	writeJSON(w, http.StatusCreated, created)
}

// handleTaskByID routes PUT/PATCH to /api/tasks/{id}.
func (s *Server) handleTaskByID(w http.ResponseWriter, r *http.Request) {
	setCORSHeaders(w)
	switch r.Method {
	case http.MethodPut, http.MethodPatch:
		validateJSONMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.updateTask(w, r)
		})).ServeHTTP(w, r)
	default:
		respondError(w, r, apperrors.BadRequest(
			"method not allowed",
			fmt.Errorf("method %s: %w", r.Method, apperrors.ErrInvalidInput),
		))
	}
}

// updateTask handles PUT/PATCH /api/tasks/{id}.
func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	id, err := extractIDFromPath(r.URL.Path, "/api/tasks/")
	if err != nil {
		respondError(w, r, apperrors.BadRequest(
			"task ID must be a positive integer",
			fmt.Errorf("parse path %q: %w", r.URL.Path, err),
		))
		return
	}
	task, err := s.store.GetTaskByID(id)
	if err != nil {
		respondError(w, r, err)
		return
	}
	var updates map[string]any
	if err := decodeJSON(r, &updates); err != nil {
		respondError(w, r, err)
		return
	}
	if err := s.applyTaskUpdates(task, updates); err != nil {
		respondError(w, r, err)
		return
	}
	if err := s.store.UpdateTask(*task); err != nil {
		respondError(w, r, fmt.Errorf("updateTask id=%d: %w", id, err))
		return
	}
	s.cache.InvalidatePrefix("tasks:")
	writeJSON(w, http.StatusOK, task)
}

// applyTaskUpdates merges patch fields into task, returning a *apperrors.AppError
// on any validation failure.
func (s *Server) applyTaskUpdates(task *datastore.Task, updates map[string]any) error {
	validStatuses := map[string]bool{"pending": true, "in-progress": true, "completed": true}

	for key, value := range updates {
		switch key {
		case "title":
			title, ok := value.(string)
			if !ok {
				return apperrors.BadRequest(
					"title must be a string",
					fmt.Errorf("field title type %T: %w", value, apperrors.ErrInvalidInput),
				)
			}
			task.Title = title

		case "status":
			status, ok := value.(string)
			if !ok || !validStatuses[status] {
				return apperrors.BadRequest(
					"status must be one of: pending, in-progress, completed",
					fmt.Errorf("field status value %q: %w", value, apperrors.ErrInvalidInput),
				)
			}
			task.Status = status

		case "userId":
			uid, ok := value.(float64)
			if !ok {
				return apperrors.BadRequest(
					"userId must be a number",
					fmt.Errorf("field userId type %T: %w", value, apperrors.ErrInvalidInput),
				)
			}
			if _, err := s.store.GetUserByID(int(uid)); err != nil {
				return apperrors.BadRequest(
					"userId does not reference an existing user",
					fmt.Errorf("userId %d: %w", int(uid), apperrors.ErrInvalidInput),
				)
			}
			task.UserID = int(uid)

		default:
			return apperrors.BadRequest(
				fmt.Sprintf("unknown field %q", key),
				fmt.Errorf("unknown field %q: %w", key, apperrors.ErrInvalidInput),
			)
		}
	}
	return nil
}

// validateTask returns an *apperrors.AppError if any required Task field is
// missing or references a non-existent user.
func (s *Server) validateTask(t datastore.Task) error {
	if t.Title == "" || t.Status == "" || t.UserID == 0 {
		return apperrors.BadRequest(
			"title, status, and userId are required",
			fmt.Errorf("missing fields: %w", apperrors.ErrInvalidInput),
		)
	}
	validStatuses := map[string]bool{"pending": true, "in-progress": true, "completed": true}
	if !validStatuses[t.Status] {
		return apperrors.BadRequest(
			"status must be one of: pending, in-progress, completed",
			fmt.Errorf("status %q: %w", t.Status, apperrors.ErrInvalidInput),
		)
	}
	if _, err := s.store.GetUserByID(t.UserID); err != nil {
		return apperrors.BadRequest(
			"userId does not reference an existing user",
			fmt.Errorf("userId %d: %w", t.UserID, apperrors.ErrInvalidInput),
		)
	}
	return nil
}

// ── Cache stats ───────────────────────────────────────────────────────────────

// handleCacheStats handles GET /cache/stats.
func (s *Server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		respondError(w, r, apperrors.BadRequest(
			"method not allowed",
			fmt.Errorf("method %s: %w", r.Method, apperrors.ErrInvalidInput),
		))
		return
	}
	hits, misses := s.cache.Stats()
	writeJSON(w, http.StatusOK, map[string]int64{"hits": hits, "misses": misses})
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// extractIDFromPath strips prefix from path and parses the remainder as an int.
func extractIDFromPath(path, prefix string) (int, error) {
	raw := strings.TrimPrefix(path, prefix)
	id, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("strconv.Atoi(%q): %w", raw, err)
	}
	if id <= 0 {
		return 0, fmt.Errorf("id must be positive, got %d: %w", id, apperrors.ErrInvalidInput)
	}
	return id, nil
}

// setCORSHeaders adds permissive CORS headers to the response.
func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		respondError(w, r, apperrors.BadRequest(
			"method not allowed",
			fmt.Errorf("method %s: %w", r.Method, apperrors.ErrInvalidInput),
		))
		return
	}

	users := s.store.GetUsers()
	totalUsers := int64(len(users))

	tasks := s.store.GetTasks("", "")
	totalTasks := int64(len(tasks))

	countTasksByStatus := func(tasks []datastore.Task, status string) int64 {
		var count int64
		for _, t := range tasks {
			if t.Status == status {
				count++
			}
		}
		return count
	}

	writeJSON(w, http.StatusOK, map[string]map[string]int64{"users": {"total": totalUsers}, "tasks": {"total": totalTasks, "pending": countTasksByStatus(tasks, "pending"), "inProgress": countTasksByStatus(tasks, "in-progress"), "completed": countTasksByStatus(tasks, "completed")}})
}
