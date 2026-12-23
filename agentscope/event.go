package agentscope

import (
	"bytes"
	"context"
	"errors"
	"time"
)

// ErrCommitUnknown signals that the writer cannot tell whether Append committed.
var ErrCommitUnknown = errors.New("event commit outcome unknown")

// Recorder appends events atomically. A nil error confirms durability. An error
// other than ErrCommitUnknown confirms absence. Repeating an identical event
// must be idempotent and report the outcome for that identity across attempts.
// Calls from distinct runs can overlap.
type Recorder interface {
	Append(context.Context, ExecutionEvent) error
}

// SnapshotReader supplies ordered events for a historical run.
type SnapshotReader interface {
	Snapshot(context.Context, string) ([]ExecutionEvent, error)
}

const (
	EventRunStarted  = "run_started"
	EventRunFinished = "run_finished"
)

const (
	EventModelCallStarted  = "model_call_started"
	EventModelStreamChunk  = "model_stream_chunk"
	EventModelCallFinished = "model_call_finished"
	EventToolCallStarted   = "tool_call_started"
	EventToolCallFinished  = "tool_call_finished"
)

// ExecutionEvent is the SDK recording boundary. Payload contains the JSON
// representation of run options, an operation payload or the final outcome.
type ExecutionEvent struct {
	EventID  string
	RunID    string
	CallID   string
	Sequence uint64
	At       time.Time
	Kind     string
	Payload  []byte
}

var ErrRunNotFound = errors.New("run not found")

func SameEvent(a, b ExecutionEvent) bool {
	return a.EventID == b.EventID && a.RunID == b.RunID && a.CallID == b.CallID && a.Kind == b.Kind && a.At.Equal(b.At) && a.Sequence == b.Sequence && bytes.Equal(a.Payload, b.Payload)
}
