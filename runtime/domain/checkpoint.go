package domain

import (
	"encoding/json"
	"errors"
	"time"
)

var (
	ErrCheckpointCorrupt  = errors.New("checkpoint_corrupt")
	ErrCheckpointNotFound = errors.New("checkpoint_not_found")
	ErrEffectCorrupt      = errors.New("effect_corrupt")
)

type CheckpointMetadata struct {
	ID        string `json:"checkpoint_id"`
	TaskID    string `json:"task_id"`
	AttemptID string `json:"attempt_id"`
	Sequence  uint64 `json:"sequence"`
	WorkerCapability
	StateBytes *int64    `json:"state_bytes,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

type CheckpointSnapshot struct {
	CheckpointMetadata
	State json.RawMessage `json:"state,omitempty"`
}

type RecoveryAction string

const (
	SaveCheckpoint RecoveryAction = "checkpoints/save"
	LoadCheckpoint RecoveryAction = "checkpoints/load"
	RecordEffect   RecoveryAction = "effects/record"
	LookupEffect   RecoveryAction = "effects/lookup"
)

type RecoveryRequest struct {
	FencingToken uint64          `json:"fencing_token"`
	CheckpointID string          `json:"checkpoint_id,omitempty"`
	RequestID    string          `json:"request_id,omitempty"`
	State        json.RawMessage `json:"state,omitempty"`
	EffectKey    string          `json:"effect_key,omitempty"`
	Output       json.RawMessage `json:"output,omitempty"`
}

type RecoveryResponse struct {
	Checkpoint *CheckpointSnapshot `json:"checkpoint,omitempty"`
	Output     json.RawMessage     `json:"output,omitempty"`
}
