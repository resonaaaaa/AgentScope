package domain

import (
	"errors"
	"time"
)

var (
	ErrWorkerUnavailable = errors.New("worker_unavailable")
	ErrLeaseLost         = errors.New("lease_lost")
)

type WorkerStatus string

const (
	Active       WorkerStatus = "active"
	Draining     WorkerStatus = "draining"
	Offline      WorkerStatus = "offline"
	LeaseTTL                  = 30 * time.Second
	HeartbeatTTL              = 45 * time.Second
)

type WorkerCapability struct {
	AgentType     string `json:"agent_type"`
	AgentVersion  string `json:"agent_version"`
	SchemaVersion string `json:"schema_version"`
}

type Registration struct {
	MaxConcurrency int                `json:"max_concurrency"`
	Capabilities   []WorkerCapability `json:"capabilities"`
}

type Worker struct {
	ID              string       `json:"worker_id"`
	RegistrationID  string       `json:"registration_id,omitempty"`
	Status          WorkerStatus `json:"status"`
	RegisteredAt    time.Time    `json:"registered_at"`
	LastHeartbeatAt time.Time    `json:"last_heartbeat_at"`
	Registration
}

type Lease struct {
	ResumeCheckpointID string    `json:"resume_checkpoint_id,omitempty"`
	TaskID             string    `json:"task_id"`
	AttemptID          string    `json:"attempt_id"`
	WorkerID           string    `json:"worker_id"`
	FencingToken       uint64    `json:"fencing_token"`
	ExpiresAt          time.Time `json:"expires_at"`
	RenewedAt          time.Time `json:"renewed_at"`
}

type TraceContext struct {
	Parent string `json:"traceparent"`
	State  string `json:"tracestate,omitempty"`
}
type Assignment struct {
	Links   []TraceContext `json:"links,omitempty"`
	Task    Task           `json:"task"`
	Attempt Attempt        `json:"attempt"`
	Lease   Lease          `json:"lease"`
}

type Action string

const (
	Start   Action = "start"
	Renew   Action = "renew"
	Release Action = "release"
)

func (t Task) DeadlinePassed(now time.Time) bool {
	return t.Policy.Deadline != nil && !now.Before(*t.Policy.Deadline)
}

func (t Task) LeaseEnd(now time.Time) time.Time {
	end := now.Add(LeaseTTL)
	if dl := t.Policy.Deadline; dl != nil && dl.Before(end) {
		return *dl
	}
	return end
}

// Recovery never treats a user cancellation as a retry.
func (t Task) Recovery(now time.Time) (TaskStatus, string) {
	if t.Status == CancelRequested {
		return Cancelled, ""
	}
	if t.DeadlinePassed(now) {
		return Failed, "task_deadline_exceeded"
	}
	if t.AttemptCount >= t.Policy.MaxAttempts {
		return Failed, "max_attempts_exceeded"
	}
	return Pending, ""
}
