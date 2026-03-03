// Package datastore manages in-memory Users and Tasks, backed by a JSON file.
package datastore

import (
	"encoding/json"
	"errors"
	"fmt"
	"go-backend/apperrors"
	"os"
	"strconv"
	"sync"
)

// Store is a goroutine-safe repository backed by a JSON file for persistence.
type Store struct {
	mu    sync.RWMutex
	users []User
	tasks []Task
	file  string
}

// fileData mirrors the top-level JSON structure used for persistence.
type fileData struct {
	Users []User `json:"users"`
	Tasks []Task `json:"tasks"`
}

// NewStore initialises a Store and loads any existing data from filePath.
// If the file does not exist it starts with an empty dataset.
func NewStore(filePath string) (*Store, error) {
	s := &Store{
		users: []User{},
		tasks: []Task{},
		file:  filePath,
	}
	if err := s.loadFromFile(); err != nil {
		return nil, fmt.Errorf("NewStore: %w", err)
	}
	return s, nil
}

// Check verifies the backing file is accessible.
// Returns an *apperrors.AppError so callers can distinguish storage failures.
func (s *Store) Check() error {
	if _, err := os.Stat(s.file); err != nil {
		if os.IsNotExist(err) {
			return apperrors.Internal(
				"data store unavailable",
				fmt.Errorf("backing file %q does not exist: %w", s.file, apperrors.ErrStorageFailure),
			)
		}
		return apperrors.Internal(
			"data store unavailable",
			fmt.Errorf("stat %q: %w", s.file, err),
		)
	}
	return nil
}

// ── Users ─────────────────────────────────────────────────────────────────────

// GetUsers returns a shallow copy of all users.
func (s *Store) GetUsers() []User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]User, len(s.users))
	copy(result, s.users)
	return result
}

// GetUserByID returns a copy of the user with the given ID.
// Returns an *apperrors.AppError wrapping ErrNotFound when no match exists.
func (s *Store) GetUserByID(id int) (*User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.users {
		if s.users[i].ID == id {
			u := s.users[i]
			return &u, nil
		}
	}
	return nil, apperrors.NotFound(
		"user",
		fmt.Errorf("id %d: %w", id, apperrors.ErrNotFound),
	)
}

// AddUser appends a new user (assigning a unique ID) and persists the change.
// Returns the user with its server-assigned ID populated.
func (s *Store) AddUser(user User) (User, error) {
	s.mu.Lock()
	user.ID = nextUserID(s.users)
	s.users = append(s.users, user)
	snapshot := s.snapshot()
	s.mu.Unlock()

	if err := s.writeFile(snapshot); err != nil {
		return User{}, fmt.Errorf("AddUser: %w", err)
	}
	return user, nil
}

// ── Tasks ─────────────────────────────────────────────────────────────────────

// GetTasks returns tasks filtered by optional status and userID query strings.
// Empty strings mean "no filter".
func (s *Store) GetTasks(status, userID string) []Task {
	s.mu.RLock()
	defer s.mu.RUnlock()

	uid, filterByUser := parseUserID(userID)

	var result []Task
	for _, t := range s.tasks {
		if status != "" && t.Status != status {
			continue
		}
		if filterByUser && t.UserID != uid {
			continue
		}
		result = append(result, t)
	}
	return result
}

// GetTaskByID returns a copy of the task with the given ID.
// Returns an *apperrors.AppError wrapping ErrNotFound when no match exists.
func (s *Store) GetTaskByID(id int) (*Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.tasks {
		if s.tasks[i].ID == id {
			t := s.tasks[i]
			return &t, nil
		}
	}
	return nil, apperrors.NotFound(
		"task",
		fmt.Errorf("id %d: %w", id, apperrors.ErrNotFound),
	)
}

// AddTask appends a new task (assigning a unique ID) and persists the change.
// Returns the task with its server-assigned ID populated.
func (s *Store) AddTask(task Task) (Task, error) {
	s.mu.Lock()
	task.ID = nextTaskID(s.tasks)
	s.tasks = append(s.tasks, task)
	snapshot := s.snapshot()
	s.mu.Unlock()

	if err := s.writeFile(snapshot); err != nil {
		return Task{}, fmt.Errorf("AddTask: %w", err)
	}
	return task, nil
}

// UpdateTask replaces the stored task that shares updatedTask.ID and persists.
func (s *Store) UpdateTask(updatedTask Task) error {
	s.mu.Lock()
	idx := -1
	for i := range s.tasks {
		if s.tasks[i].ID == updatedTask.ID {
			idx = i
			break
		}
	}
	if idx == -1 {
		s.mu.Unlock()
		return apperrors.NotFound(
			"task",
			fmt.Errorf("id %d: %w", updatedTask.ID, apperrors.ErrNotFound),
		)
	}
	s.tasks[idx] = updatedTask
	snapshot := s.snapshot()
	s.mu.Unlock()

	if err := s.writeFile(snapshot); err != nil {
		return fmt.Errorf("UpdateTask: %w", err)
	}
	return nil
}

// ── Internal helpers ──────────────────────────────────────────────────────────

// snapshot returns a deep copy of current data.
// Must be called while holding mu (read or write).
func (s *Store) snapshot() fileData {
	users := make([]User, len(s.users))
	copy(users, s.users)
	tasks := make([]Task, len(s.tasks))
	copy(tasks, s.tasks)
	return fileData{Users: users, Tasks: tasks}
}

// writeFile serialises data to the backing JSON file.
// Does NOT hold the mutex, allowing concurrent reads during I/O.
func (s *Store) writeFile(data fileData) error {
	f, err := os.Create(s.file)
	if err != nil {
		return apperrors.Internal(
			"could not save data",
			fmt.Errorf("create %q: %w", s.file, err),
		)
	}
	defer f.Close()

	if err := json.NewEncoder(f).Encode(data); err != nil {
		return apperrors.Internal(
			"could not save data",
			fmt.Errorf("encode to %q: %w", s.file, err),
		)
	}
	return nil
}

// loadFromFile reads the backing JSON file into memory.
// Must be called before the Store is shared across goroutines.
func (s *Store) loadFromFile() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := os.Open(s.file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // no file yet – start with empty data
		}
		return fmt.Errorf("open %q: %w", s.file, err)
	}
	defer f.Close()

	var data fileData
	if err := json.NewDecoder(f).Decode(&data); err != nil {
		return fmt.Errorf("decode %q: %w", s.file, err)
	}
	s.users = data.Users
	s.tasks = data.Tasks
	return nil
}

// nextUserID returns max(existing IDs) + 1.
func nextUserID(users []User) int {
	max := 0
	for _, u := range users {
		if u.ID > max {
			max = u.ID
		}
	}
	return max + 1
}

// nextTaskID returns max(existing IDs) + 1.
func nextTaskID(tasks []Task) int {
	max := 0
	for _, t := range tasks {
		if t.ID > max {
			max = t.ID
		}
	}
	return max + 1
}

// parseUserID converts a query-string value to an int.
// Returns (0, false) when the string is empty or not a valid integer.
func parseUserID(raw string) (int, bool) {
	if raw == "" {
		return 0, false
	}
	id, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return id, true
}
