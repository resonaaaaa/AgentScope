package recording

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

// memoryRun is an internal structure that holds the state of a Run and its associated events in memory.
type memoryRun struct {
	run     Run
	events  []ExecutionEvent
	pending map[string]pendingCall
	seen    map[string]struct{}
}

// InMemoryRecorder keeps append-only events for a process-local Run.
type InMemoryRecorder struct {
	sdk  map[string]*sdkRun
	mu   sync.Mutex
	runs map[string]*memoryRun
}

// StartRun initializes a new Run in the recorder. It returns an error if the run ID is invalid or already exists.
func (r *InMemoryRecorder) StartRun(ctx context.Context, run Run) error {
	if r == nil || ctx == nil {
		return errors.New("recorder or context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validName(run.ID) {
		return errors.New("invalid run ID")
	}
	if !validName(run.AgentType) || !validName(run.AgentVersion) {
		return errors.New("invalid agent type or version")
	}
	if len(run.Config) > 0 && !json.Valid(run.Config) {
		return errors.New("invalid run config JSON")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.runs == nil {
		r.runs = make(map[string]*memoryRun)
	}
	if _, exists := r.runs[run.ID]; exists {
		return fmt.Errorf("run %q already exists", run.ID)
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now().UTC()
	}
	run.Status = RunRunning
	run.RecordingStatus = RecordingPending
	run.LastSequence = 1
	run.Output, run.Error, run.RecordingError, run.FinishedAt = nil, nil, nil, nil
	copy, err := cloneRun(run)
	if err != nil {
		return err
	}
	r.runs[run.ID] = &memoryRun{
		run: copy, pending: make(map[string]pendingCall), seen: make(map[string]struct{}),
		events: []ExecutionEvent{{RunID: run.ID, Sequence: run.LastSequence, Kind: EventRunStarted, At: run.StartedAt}},
	}
	return nil
}

// Append adds an ExecutionEvent to the recorder for the specified run. It returns an error if the run does not exist, if the run is no longer pending, or if the event is invalid.
func (r *InMemoryRecorder) Append(ctx context.Context, event ExecutionEvent) error {
	if r == nil || ctx == nil {
		return errors.New("recorder or context is nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.runs[event.RunID]
	if !ok {
		return fmt.Errorf("run %q not found", event.RunID)
	}
	if entry.run.RecordingStatus != RecordingPending {
		return errors.New("run recording is no longer pending")
	}
	fail := func(err error) error {
		entry.run.RecordingStatus = RecordingFailed
		if entry.run.RecordingError == nil {
			entry.run.RecordingError = RecordError(err)
		}
		return err
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	copy, err := cloneEvent(event)
	if err != nil {
		return fail(err)
	}
	if copy.At.IsZero() {
		copy.At = time.Now().UTC()
	}
	copy.Sequence = entry.run.LastSequence + 1
	if err := copy.Validate(); err != nil {
		return fail(err)
	}
	if (copy.Kind == EventModelCallStarted || copy.Kind == EventToolCallStarted) && hasCallID(entry.seen, copy.CallID) {
		return fail(errors.New("call ID already used"))
	}
	if err := validateCallEvent(copy, entry.pending); err != nil {
		return fail(err)
	}
	entry.events = append(entry.events, copy)
	entry.run.LastSequence = copy.Sequence
	if copy.Kind == EventModelCallStarted || copy.Kind == EventToolCallStarted {
		entry.seen[copy.CallID] = struct{}{}
	}
	return nil
}

func hasCallID(seen map[string]struct{}, id string) bool {
	_, ok := seen[id]
	return ok
}

// FinishRun finalizes a Run in the recorder. It returns an error if the run does not exist, if the run is already finished, or if there is an error during the finish process.
func (r *InMemoryRecorder) FinishRun(ctx context.Context, runID string, output *agentscope.Message, runErr error) error {
	if r == nil || ctx == nil {
		return errors.New("recorder or context is nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.runs[runID]
	if !ok {
		return fmt.Errorf("run %q not found", runID)
	}
	if entry.run.FinishedAt != nil {
		return errors.New("run already finished")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	next, event, err := FinalizeRun(entry.run, entry.run.LastSequence+1, time.Now().UTC(), len(entry.pending) != 0, output, runErr)
	if err != nil {
		return err
	}
	copy, err := cloneEvent(event)
	if err != nil {
		return err
	}
	entry.run = next
	entry.events = append(entry.events, copy)
	if next.RecordingStatus == RecordingFailed {
		return &WriteError{Stage: "incomplete", Cause: errors.New("run recording is incomplete")}
	}
	return nil
}

// Snapshot returns independent copies of a Run and its ordered events.
func (r *InMemoryRecorder) Snapshot(ctx context.Context, runID string) (Snapshot, error) {
	if r == nil {
		return Snapshot{}, errors.New("recorder is nil")
	}
	if ctx == nil {
		return Snapshot{}, errors.New("snapshot context is nil")
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	entry, ok := r.runs[runID]
	if !ok {
		return Snapshot{}, fmt.Errorf("%w: %q", ErrRunNotFound, runID)
	}
	run, err := cloneRun(entry.run)
	if err != nil {
		return Snapshot{}, err
	}
	events := make([]ExecutionEvent, len(entry.events))
	for i, event := range entry.events {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		events[i], err = cloneEvent(event)
		if err != nil {
			return Snapshot{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{Run: run, Events: events}
	if run.LastSequence != uint64(len(events)) {
		return Snapshot{}, ErrInvalidRecording
	}
	if err := snapshot.Validate(); err != nil {
		return Snapshot{}, err
	}
	return snapshot, nil
}

// cloneRun creates a deep copy of a Run using JSON serialization. It returns the copied Run and any error encountered during the process.
func cloneRun(run Run) (Run, error) {
	var copy Run
	data, err := json.Marshal(run)
	if err == nil {
		err = json.Unmarshal(data, &copy)
		copy.Config = slices.Clone(run.Config)
	}
	return copy, err
}

// cloneEvent creates a deep copy of an ExecutionEvent using JSON serialization. It returns the copied ExecutionEvent and any error encountered during the process.
func cloneEvent(event ExecutionEvent) (ExecutionEvent, error) {
	var copy ExecutionEvent
	data, err := json.Marshal(event)
	if err == nil {
		err = json.Unmarshal(data, &copy)
	}
	return copy, err
}

// cloneMessage creates a deep copy of an agentscope.Message using JSON serialization. It returns the copied Message and any error encountered during the process.
func cloneMessage(message agentscope.Message) (agentscope.Message, error) {
	var copy agentscope.Message
	data, err := json.Marshal(message)
	if err == nil {
		err = json.Unmarshal(data, &copy)
	}
	return copy, err
}
