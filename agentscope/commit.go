package agentscope

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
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

func newID() string {
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

type eventCommitter struct {
	mu           sync.Mutex
	recorder     Recorder
	runID        string
	lastSequence uint64
	blocked      error
}

func (c *eventCommitter) commit(ctx context.Context, event ExecutionEvent, stage FailureStage) error {
	if c.recorder == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blocked != nil {
		return c.blocked
	}

	event.RunID = c.runID
	event.EventID = newID()
	event.Sequence = c.lastSequence + 1
	event.At = time.Now().UTC()
	err := c.recorder.Append(ctx, event)
	if errors.Is(err, ErrCommitUnknown) {
		confirm, cancel := cleanupContext(ctx)
		defer cancel()
		err = c.recorder.Append(confirm, event)
	}
	if err != nil {
		failure := &SDKError{Kind: ErrRecording, Stage: stage, Operation: event.Kind, RunID: c.runID, CallID: event.CallID, Cause: err}
		if errors.Is(err, ErrCommitUnknown) {
			c.blocked = failure
		}
		return failure
	}
	c.lastSequence = event.Sequence
	return nil
}
