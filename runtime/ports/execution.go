package ports

import (
	"context"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type AttemptBinding struct {
	OwnerID   string
	TaskID    string
	AttemptID string
	WorkerID  string
	RunID     string
	Status    string
	Terminal  bool
}

type EffectCursor struct {
	CreatedAt time.Time
	EffectID  string
}

type EffectRecord struct {
	EffectID    string
	TaskID      string
	EffectKey   string
	AttemptID   string
	CreatedAt   time.Time
	OutputBytes int64
}

type EffectRaw struct {
	EffectID  string
	TaskID    string
	EffectKey string
	Output    []byte
}

// ExecutionStore provides owner-scoped read queries against the Runtime database for Execution Explorer.
type ExecutionStore interface {
	GetExecutionSummary(ctx context.Context, owner, taskID string) (d.ExecutionSummary, error)
	GetAttemptBinding(ctx context.Context, owner, taskID, attemptID string) (AttemptBinding, error)
	GetCheckpointMetadata(ctx context.Context, owner, taskID, checkpointID string) (d.CheckpointMetadata, error)
	GetCheckpointRawState(ctx context.Context, owner, taskID, checkpointID string) ([]byte, error)
	ListEffects(ctx context.Context, owner, taskID string, before *EffectCursor, limit int) ([]EffectRecord, error)
	GetEffectRaw(ctx context.Context, owner, taskID, effectID string) (EffectRaw, error)
	ListEffectAccesses(ctx context.Context, owner, taskID, effectID, attemptID string, afterSeq uint64, limit int) ([]d.EffectAccessSummary, error)
}

// RecordingReader provides bounded, owner-authorized read access to the isolated SDK recording store.
type RecordingReader interface {
	InspectAttemptRun(ctx context.Context, binding AttemptBinding, headOnly bool) (d.AttemptRunSummary, error)
	ListRunEvents(ctx context.Context, binding AttemptBinding, throughSeq, afterSeq uint64, limit int) (d.RunEventsPage, error)
	ListRunCalls(ctx context.Context, binding AttemptBinding, throughSeq, afterSeq uint64, startSeq *uint64, limit int) (d.RunCallsPage, error)
	GetRunEventRaw(ctx context.Context, binding AttemptBinding, seq uint64) ([]byte, error)
}
