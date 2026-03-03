// Package datastore provides the persistence layer for go-backend.
//
// # Overview
//
// Store is the central type. It holds Users and Tasks in memory and
// serialises the full dataset to a JSON file on every write. On startup,
// NewStore reads the file back into memory so data survives restarts.
//
// # Concurrency model
//
// Store uses a sync.RWMutex to protect its in-memory slices:
//
//   - Read methods (GetUsers, GetUserByID, GetTasks, GetTaskByID) acquire
//     a shared read-lock, allowing many concurrent readers.
//
//   - Write methods (AddUser, AddTask, UpdateTask) acquire an exclusive
//     write-lock, mutate the slice, take a snapshot of the data, then
//     release the lock before calling writeFile.
//
// Releasing the lock before I/O is deliberate: it prevents a deadlock that
// would occur if writeFile tried to acquire a read-lock while a write-lock
// was still held on the same mutex. It also means concurrent reads can
// proceed while the file is being written.
//
// # IDs
//
// IDs are assigned by the store, not the caller. Each Add method computes
// max(existing IDs) + 1 while holding the write-lock, so IDs are unique
// and monotonically increasing even under concurrent writes.
//
// # Error types
//
// All errors returned by exported methods are either:
//
//   - *apperrors.AppError with Code 404 (wrapping ErrNotFound) when a
//     requested resource does not exist.
//   - *apperrors.AppError with Code 500 (wrapping ErrStorageFailure) when
//     a file operation fails.
//
// Callers can test the sentinel with errors.Is and extract HTTP codes with
// apperrors.HTTPCode.
package datastore
