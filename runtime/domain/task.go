// Package domain defines the task lifecycle independently of SDK runs.
package domain

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var (
	ErrTaskNotFound        = errors.New("task_not_found")
	ErrInvalidTaskInput    = errors.New("invalid_task_input")
	ErrTaskStateConflict   = errors.New("task_state_conflict")
	ErrIdempotencyConflict = errors.New("idempotency_conflict")
	ErrUnauthorized        = errors.New("unauthorized")
	ErrForbidden           = errors.New("forbidden")
	ErrStorageUnavailable  = errors.New("storage_unavailable")
	ErrInternal            = errors.New("internal_error")
)

type TaskStatus string

const (
	Pending         TaskStatus = "pending"
	Running         TaskStatus = "running"
	CancelRequested TaskStatus = "cancel_requested"
	Succeeded       TaskStatus = "succeeded"
	Failed          TaskStatus = "failed"
	Cancelled       TaskStatus = "cancelled"
)

func (s TaskStatus) Valid() bool {
	switch s {
	case Pending, Running, CancelRequested, Succeeded, Failed, Cancelled:
		return true
	}
	return false
}

type ExecutionPolicy struct {
	Priority       int32      `json:"priority"`
	MaxAttempts    int32      `json:"max_attempts"`
	TimeoutSeconds int64      `json:"timeout_seconds"`
	Deadline       *time.Time `json:"deadline_at,omitempty"`
}

type Definition struct {
	AgentType     string          `json:"agent_type"`
	AgentVersion  string          `json:"agent_version"`
	SchemaVersion string          `json:"schema_version"`
	Input         json.RawMessage `json:"input,omitempty"`
	Config        json.RawMessage `json:"config,omitempty"`
	Policy        ExecutionPolicy `json:"execution_policy"`
}

type Task struct {
	ID      string `json:"task_id"`
	OwnerID string `json:"-"`
	Definition
	Status           TaskStatus `json:"status"`
	FencingToken     uint64     `json:"-"`
	AttemptCount     int32      `json:"attempt_count"`
	ErrorCode        string     `json:"error_code,omitempty"`
	CurrentAttemptID *string    `json:"current_attempt_id,omitempty"`
	Version          uint64     `json:"version"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	StartedAt        *time.Time `json:"started_at,omitempty"`
	FinishedAt       *time.Time `json:"finished_at,omitempty"`
}

func (t *Task) Transition(next TaskStatus, now time.Time) error {
	allowed := false
	switch t.Status {
	case Pending:
		allowed = next == Running || next == Cancelled || next == Failed && t.DeadlinePassed(now)
	case Running:
		allowed = next == Succeeded || next == Failed || next == Pending || next == CancelRequested
	case CancelRequested:
		allowed = next == Succeeded || next == Failed || next == Cancelled
	}
	if !allowed {
		return ErrTaskStateConflict
	}
	t.Status = next
	t.UpdatedAt = now
	t.Version++
	if next == Running && t.StartedAt == nil {
		t.StartedAt = &now
	}
	if next == Succeeded || next == Failed || next == Cancelled {
		t.FinishedAt = &now
	}
	if next == Pending {
		t.CurrentAttemptID = nil
	}
	return nil
}

type Attempt struct {
	ResumeCheckpointID string     `json:"resume_checkpoint_id,omitempty"`
	ID                 string     `json:"attempt_id"`
	TaskID             string     `json:"task_id"`
	WorkerID           *string    `json:"worker_id,omitempty"`
	RunID              *string    `json:"run_id,omitempty"`
	Number             int        `json:"attempt_number"`
	FencingToken       uint64     `json:"fencing_token"`
	Status             string     `json:"status"`
	CreatedAt          time.Time  `json:"created_at"`
	StartedAt          *time.Time `json:"started_at,omitempty"`
	FinishedAt         *time.Time `json:"finished_at,omitempty"`
	ErrorCode          *string    `json:"error_code,omitempty"`
	ErrorMessage       *string    `json:"error_message,omitempty"`
}

type TaskEvent struct {
	ID        string          `json:"event_id"`
	TaskID    string          `json:"task_id"`
	Sequence  uint64          `json:"sequence"`
	Type      string          `json:"event_type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

type IdempotencyRecord struct {
	OwnerID, Key, RequestHash, TaskID string
	CreatedAt, ExpiresAt              time.Time
}

// NewID encodes Unix milliseconds and 74 random bits as UUIDv7.
func NewID() string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli())<<16)
	rand.Read(b[6:])
	b[6] = b[6]&15 | 0x70
	b[8] = b[8]&63 | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
