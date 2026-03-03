// Package datastore defines shared domain types and the data persistence layer.
// It is the single source of truth for User, Task, and response envelope types.
package datastore

// User represents an application user.
type User struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

// Task represents a unit of work assigned to a user.
type Task struct {
	ID     int    `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	UserID int    `json:"userId"`
}

// UsersResponse is the JSON envelope returned by the list-users endpoint.
type UsersResponse struct {
	Users []User `json:"users"`
	Count int    `json:"count"`
}

// TasksResponse is the JSON envelope returned by the list-tasks endpoint.
type TasksResponse struct {
	Tasks []Task `json:"tasks"`
	Count int    `json:"count"`
}
