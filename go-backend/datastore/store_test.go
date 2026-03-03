package datastore_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"go-backend/apperrors"
	"go-backend/datastore"
)

// ── Test helpers ──────────────────────────────────────────────────────────────

// newTempStore creates a Store backed by a temp file that is removed after t ends.
func newTempStore(t *testing.T) *datastore.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test_data.json")
	s, err := datastore.NewStore(path)
	if err != nil {
		t.Fatalf("newTempStore: %v", err)
	}
	return s
}

// seedUser adds a user and fails the test on error.
func seedUser(t *testing.T, s *datastore.Store, u datastore.User) datastore.User {
	t.Helper()
	if _, err := s.AddUser(u); err != nil {
		t.Fatalf("seedUser: %v", err)
	}
	// Re-fetch so we have the server-assigned ID.
	users := s.GetUsers()
	return users[len(users)-1]
}

// seedTask adds a task and fails the test on error.
func seedTask(t *testing.T, s *datastore.Store, task datastore.Task) datastore.Task {
	t.Helper()
	if _, err := s.AddTask(task); err != nil {
		t.Fatalf("seedTask: %v", err)
	}
	tasks := s.GetTasks("", "")
	return tasks[len(tasks)-1]
}

// ── NewStore ──────────────────────────────────────────────────────────────────

func TestNewStore_EmptyFile_StartsEmpty(t *testing.T) {
	s := newTempStore(t)
	if got := s.GetUsers(); len(got) != 0 {
		t.Errorf("GetUsers() on new store = %d items, want 0", len(got))
	}
	if got := s.GetTasks("", ""); len(got) != 0 {
		t.Errorf("GetTasks() on new store = %d items, want 0", len(got))
	}
}

func TestNewStore_MissingFile_DoesNotError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does_not_exist.json")
	_, err := datastore.NewStore(path)
	if err != nil {
		t.Errorf("NewStore with missing file returned error: %v", err)
	}
}

func TestNewStore_CorruptFile_ReturnsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(path, []byte("{bad json"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := datastore.NewStore(path)
	if err == nil {
		t.Error("NewStore with corrupt JSON returned nil error, want error")
	}
}

// ── Check ─────────────────────────────────────────────────────────────────────

func TestCheck_ExistingFile_ReturnsNil(t *testing.T) {
	s := newTempStore(t)
	// Persist at least one write so the file is created.
	_, _ = s.AddUser(datastore.User{Name: "a", Email: "a@a.com", Role: "user"})
	if err := s.Check(); err != nil {
		t.Errorf("Check() on existing file = %v, want nil", err)
	}
}

func TestCheck_MissingFile_ReturnsStorageError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "never_written.json")
	s, _ := datastore.NewStore(path)
	err := s.Check()
	if err == nil {
		t.Fatal("Check() on missing file = nil, want error")
	}
	if !errors.Is(err, apperrors.ErrStorageFailure) {
		t.Errorf("errors.Is(err, ErrStorageFailure) = false, want true; got: %v", err)
	}
}

// ── Users: AddUser / GetUsers ─────────────────────────────────────────────────

func TestAddUser_AssignsSequentialIDs(t *testing.T) {
	s := newTempStore(t)
	for _, name := range []string{"Alice", "Bob", "Carol"} {
		_, _ = s.AddUser(datastore.User{Name: name, Email: name + "@x.com", Role: "user"})
	}
	users := s.GetUsers()
	if len(users) != 3 {
		t.Fatalf("GetUsers() len = %d, want 3", len(users))
	}
	for i, u := range users {
		if u.ID != i+1 {
			t.Errorf("users[%d].ID = %d, want %d", i, u.ID, i+1)
		}
	}
}

func TestGetUsers_ReturnsCopy_MutationDoesNotAffectStore(t *testing.T) {
	s := newTempStore(t)
	seedUser(t, s, datastore.User{Name: "Alice", Email: "a@a.com", Role: "user"})

	first := s.GetUsers()
	first[0].Name = "MUTATED"

	second := s.GetUsers()
	if second[0].Name == "MUTATED" {
		t.Error("mutating GetUsers() result affected internal store state")
	}
}

// ── Users: GetUserByID ────────────────────────────────────────────────────────

func TestGetUserByID_ExistingID_ReturnsUser(t *testing.T) {
	s := newTempStore(t)
	added := seedUser(t, s, datastore.User{Name: "Alice", Email: "a@a.com", Role: "admin"})

	got, err := s.GetUserByID(added.ID)
	if err != nil {
		t.Fatalf("GetUserByID(%d) error = %v", added.ID, err)
	}
	if got.Name != "Alice" {
		t.Errorf("got.Name = %q, want %q", got.Name, "Alice")
	}
}

func TestGetUserByID_NonExistentID_ReturnsNotFound(t *testing.T) {
	s := newTempStore(t)
	_, err := s.GetUserByID(999)
	if err == nil {
		t.Fatal("GetUserByID(999) = nil error, want ErrNotFound")
	}
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Errorf("errors.Is(err, ErrNotFound) = false; got: %v", err)
	}
	var ae *apperrors.AppError
	if !errors.As(err, &ae) || ae.Code != 404 {
		t.Errorf("expected *AppError with Code 404; got: %v", err)
	}
}

func TestGetUserByID_ZeroID_ReturnsNotFound(t *testing.T) {
	s := newTempStore(t)
	_, err := s.GetUserByID(0)
	if err == nil {
		t.Error("GetUserByID(0) = nil error, want error")
	}
}

// ── Tasks: AddTask / GetTasks ─────────────────────────────────────────────────

func TestAddTask_AssignsSequentialIDs(t *testing.T) {
	s := newTempStore(t)
	u := seedUser(t, s, datastore.User{Name: "Dev", Email: "d@x.com", Role: "dev"})

	for _, title := range []string{"T1", "T2", "T3"} {
		_, _ = s.AddTask(datastore.Task{Title: title, Status: "pending", UserID: u.ID})
	}
	tasks := s.GetTasks("", "")
	if len(tasks) != 3 {
		t.Fatalf("GetTasks() len = %d, want 3", len(tasks))
	}
	for i, task := range tasks {
		if task.ID != i+1 {
			t.Errorf("tasks[%d].ID = %d, want %d", i, task.ID, i+1)
		}
	}
}

func TestGetTasks_FilterByStatus(t *testing.T) {
	s := newTempStore(t)
	u := seedUser(t, s, datastore.User{Name: "Dev", Email: "d@x.com", Role: "dev"})
	_, _ = s.AddTask(datastore.Task{Title: "T1", Status: "pending", UserID: u.ID})
	_, _ = s.AddTask(datastore.Task{Title: "T2", Status: "completed", UserID: u.ID})
	_, _ = s.AddTask(datastore.Task{Title: "T3", Status: "pending", UserID: u.ID})

	got := s.GetTasks("pending", "")
	if len(got) != 2 {
		t.Errorf("GetTasks(pending) len = %d, want 2", len(got))
	}
	for _, task := range got {
		if task.Status != "pending" {
			t.Errorf("unexpected status %q in pending filter results", task.Status)
		}
	}
}

func TestGetTasks_FilterByUserID(t *testing.T) {
	s := newTempStore(t)
	u1 := seedUser(t, s, datastore.User{Name: "Alice", Email: "a@x.com", Role: "dev"})
	u2 := seedUser(t, s, datastore.User{Name: "Bob", Email: "b@x.com", Role: "dev"})
	_, _ = s.AddTask(datastore.Task{Title: "Alice task", Status: "pending", UserID: u1.ID})
	_, _ = s.AddTask(datastore.Task{Title: "Bob task", Status: "pending", UserID: u2.ID})

	got := s.GetTasks("", "1")
	if len(got) != 1 {
		t.Fatalf("GetTasks(userID=1) len = %d, want 1", len(got))
	}
	if got[0].UserID != u1.ID {
		t.Errorf("got[0].UserID = %d, want %d", got[0].UserID, u1.ID)
	}
}

func TestGetTasks_FilterByStatusAndUserID(t *testing.T) {
	s := newTempStore(t)
	u := seedUser(t, s, datastore.User{Name: "Alice", Email: "a@x.com", Role: "dev"})
	_, _ = s.AddTask(datastore.Task{Title: "pending", Status: "pending", UserID: u.ID})
	_, _ = s.AddTask(datastore.Task{Title: "done", Status: "completed", UserID: u.ID})

	got := s.GetTasks("completed", "1")
	if len(got) != 1 || got[0].Title != "done" {
		t.Errorf("combined filter returned unexpected results: %+v", got)
	}
}

func TestGetTasks_InvalidUserIDString_ReturnsAll(t *testing.T) {
	s := newTempStore(t)
	u := seedUser(t, s, datastore.User{Name: "Alice", Email: "a@x.com", Role: "dev"})
	_, _ = s.AddTask(datastore.Task{Title: "T1", Status: "pending", UserID: u.ID})

	// "abc" is not a valid int – store treats it as no filter.
	got := s.GetTasks("", "abc")
	if len(got) != 1 {
		t.Errorf("GetTasks(userID=abc) len = %d, want 1 (no filter)", len(got))
	}
}

func TestGetTasks_NoMatch_ReturnsEmptySlice(t *testing.T) {
	s := newTempStore(t)
	u := seedUser(t, s, datastore.User{Name: "Alice", Email: "a@x.com", Role: "dev"})
	_, _ = s.AddTask(datastore.Task{Title: "T1", Status: "pending", UserID: u.ID})

	got := s.GetTasks("completed", "")
	if got != nil && len(got) != 0 {
		t.Errorf("GetTasks with no match = %v, want empty", got)
	}
}

// ── Tasks: GetTaskByID ────────────────────────────────────────────────────────

func TestGetTaskByID_ExistingID_ReturnsTask(t *testing.T) {
	s := newTempStore(t)
	u := seedUser(t, s, datastore.User{Name: "Alice", Email: "a@x.com", Role: "dev"})
	added := seedTask(t, s, datastore.Task{Title: "Fix bug", Status: "pending", UserID: u.ID})

	got, err := s.GetTaskByID(added.ID)
	if err != nil {
		t.Fatalf("GetTaskByID(%d) error = %v", added.ID, err)
	}
	if got.Title != "Fix bug" {
		t.Errorf("got.Title = %q, want %q", got.Title, "Fix bug")
	}
}

func TestGetTaskByID_NonExistentID_ReturnsNotFound(t *testing.T) {
	s := newTempStore(t)
	_, err := s.GetTaskByID(404)
	if err == nil {
		t.Fatal("GetTaskByID(404) = nil, want error")
	}
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Errorf("errors.Is(err, ErrNotFound) = false; got: %v", err)
	}
}

// ── Tasks: UpdateTask ─────────────────────────────────────────────────────────

func TestUpdateTask_ExistingTask_UpdatesInPlace(t *testing.T) {
	s := newTempStore(t)
	u := seedUser(t, s, datastore.User{Name: "Alice", Email: "a@x.com", Role: "dev"})
	task := seedTask(t, s, datastore.Task{Title: "Original", Status: "pending", UserID: u.ID})

	task.Status = "completed"
	task.Title = "Updated"
	if err := s.UpdateTask(task); err != nil {
		t.Fatalf("UpdateTask() error = %v", err)
	}

	fetched, err := s.GetTaskByID(task.ID)
	if err != nil {
		t.Fatalf("GetTaskByID after update error = %v", err)
	}
	if fetched.Status != "completed" || fetched.Title != "Updated" {
		t.Errorf("updated task = %+v, want status=completed title=Updated", fetched)
	}
}

func TestUpdateTask_NonExistentID_ReturnsNotFound(t *testing.T) {
	s := newTempStore(t)
	err := s.UpdateTask(datastore.Task{ID: 999, Title: "Ghost", Status: "pending", UserID: 1})
	if err == nil {
		t.Fatal("UpdateTask(non-existent) = nil, want error")
	}
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Errorf("errors.Is(err, ErrNotFound) = false; got: %v", err)
	}
}

// ── Persistence ───────────────────────────────────────────────────────────────

func TestPersistence_DataSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "persist.json")

	// Write data.
	s1, _ := datastore.NewStore(path)
	s1.AddUser(datastore.User{Name: "Alice", Email: "a@x.com", Role: "admin"})
	s1.AddTask(datastore.Task{Title: "Task1", Status: "pending", UserID: 1})

	// Reopen and verify.
	s2, err := datastore.NewStore(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	users := s2.GetUsers()
	if len(users) != 1 || users[0].Name != "Alice" {
		t.Errorf("after reopen: users = %+v, want 1 user named Alice", users)
	}
	tasks := s2.GetTasks("", "")
	if len(tasks) != 1 || tasks[0].Title != "Task1" {
		t.Errorf("after reopen: tasks = %+v, want 1 task titled Task1", tasks)
	}
}

func TestPersistence_IDsDoNotResetOnReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ids.json")

	s1, _ := datastore.NewStore(path)
	s1.AddUser(datastore.User{Name: "First", Email: "f@x.com", Role: "user"})

	s2, _ := datastore.NewStore(path)
	s2.AddUser(datastore.User{Name: "Second", Email: "s@x.com", Role: "user"})

	users := s2.GetUsers()
	if users[0].ID == users[1].ID {
		t.Errorf("users have duplicate IDs after reopen: %d == %d", users[0].ID, users[1].ID)
	}
}

// ── Concurrency ───────────────────────────────────────────────────────────────

func TestAddUser_ConcurrentWrites_NoDuplicateIDs(t *testing.T) {
	s := newTempStore(t)
	const goroutines = 20

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := range goroutines {
		go func(n int) {
			defer wg.Done()
			_, _ = s.AddUser(datastore.User{
				Name:  "User",
				Email: "u@x.com",
				Role:  "user",
			})
			_ = n
		}(i)
	}
	wg.Wait()

	users := s.GetUsers()
	seen := make(map[int]bool, len(users))
	for _, u := range users {
		if seen[u.ID] {
			t.Errorf("duplicate user ID: %d", u.ID)
		}
		seen[u.ID] = true
	}
	if len(users) != goroutines {
		t.Errorf("got %d users, want %d", len(users), goroutines)
	}
}
