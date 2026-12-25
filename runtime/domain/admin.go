package domain

import (
	"errors"
	"slices"
	"time"
)

var (
	ErrInvalidRequest            = errors.New("invalid_request")
	ErrNotFound                  = errors.New("not_found")
	ErrWorkerNotFound            = errors.New("worker_not_found")
	ErrWorkerRegistrationChanged = errors.New("worker_registration_changed")
	ErrWorkerOffline             = errors.New("worker_offline")
	ErrWorkerHeartbeatExpired    = errors.New("worker_heartbeat_expired")
)

const (
	PermissionWorkersRead       = "workers:read"
	PermissionWorkersDrain      = "workers:drain"
	PermissionObservabilityRead = "observability:read"
)

func (s WorkerStatus) Valid() bool {
	switch s {
	case Active, Draining, Offline:
		return true
	}
	return false
}

type Operator struct {
	ID          string
	Permissions []string
}

func (o Operator) HasPermission(perm string) bool {
	return slices.Contains(o.Permissions, perm)
}

type WorkerSummary struct {
	WorkerID         string             `json:"worker_id"`
	RegistrationID   string             `json:"registration_id"`
	Status           WorkerStatus       `json:"status"`
	RegisteredAt     time.Time          `json:"registered_at"`
	LastHeartbeatAt  time.Time          `json:"last_heartbeat_at"`
	HeartbeatExpired bool               `json:"heartbeat_expired"`
	MaxConcurrency   int                `json:"max_concurrency"`
	ActiveLeaseCount int                `json:"active_lease_count"`
	Capabilities     []WorkerCapability `json:"capabilities"`
}

type WorkerPoolSummary struct {
	ObservedAt  time.Time `json:"observed_at"`
	Total       int       `json:"total"`
	Active      int       `json:"active"`
	Idle        int       `json:"idle"`
	Busy        int       `json:"busy"`
	Draining    int       `json:"draining"`
	Unavailable int       `json:"unavailable"`
	Permissions []string  `json:"permissions"`
}

type AdminLeaseSummary struct {
	TaskID    string    `json:"task_id"`
	AttemptID string    `json:"attempt_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

type WorkerDetail struct {
	ObservedAt time.Time           `json:"observed_at"`
	Worker     WorkerSummary       `json:"worker"`
	Leases     []AdminLeaseSummary `json:"leases"`
}

type AdminAttemptSummary struct {
	TaskID        string     `json:"task_id"`
	AttemptID     string     `json:"attempt_id"`
	AttemptNumber int        `json:"attempt_number"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	RunID         *string    `json:"run_id,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
	ErrorCode     *string    `json:"error_code,omitempty"`
}

type HeartbeatSample struct {
	ReceivedAt     time.Time    `json:"received_at"`
	RegistrationID string       `json:"registration_id"`
	RegisteredAt   time.Time    `json:"registered_at"`
	Status         WorkerStatus `json:"status"`
}

type DrainResult struct {
	ObservedAt time.Time     `json:"observed_at"`
	Worker     WorkerSummary `json:"worker"`
	Changed    bool          `json:"changed"`
}
