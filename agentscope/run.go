package agentscope

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

type runState uint8

const (
	runOpen runState = iota + 1
	runFinishing
	runFinished
	runFinishFailed
)

// Run coordinates a single execution. The lifecycle lock never spans recording.
type Run struct {
	mode    Mode
	history *replaySession
	used    map[identity]bool
	models  map[string]*modelRecord
	id      string
	scope   *Scope
	parent  context.Context
	options RunOptions
	mu      sync.Mutex
	state   runState
	active  map[string]*operation
	events  eventCommitter
}

func (r *Run) ID() string { return r.id }

// Mode returns the execution mode fixed when the Run was created.
func (r *Run) Mode() Mode { return r.mode }

func (o RunOutcome) valid() bool {
	if o.Error != nil && (strings.TrimSpace(o.Error.Code) == "" || strings.TrimSpace(o.Error.Message) == "") {
		return false
	}
	switch o.Status {
	case RunStatusSucceeded:
		return o.Error == nil
	case RunStatusFailed:
		return o.Error != nil
	case RunStatusCancelled:
		return true
	}
	return false
}

// Finish commits the agent outcome once. An active operation leaves the run open.
// The final write uses a bounded cleanup context detached from caller cancellation.
func (r *Run) Finish(ctx context.Context, outcome RunOutcome) error {
	if ctx == nil || !outcome.valid() {
		return validationError("Finish", r.id, ErrInvalidConfig, errors.New("invalid context or outcome"))
	}
	payload, err := json.Marshal(outcome)
	if err != nil {
		return validationError("Finish", r.id, ErrInvalidConfig, err)
	}
	r.mu.Lock()
	if r.state != runOpen {
		r.mu.Unlock()
		return validationError("Finish", r.id, ErrRunNotOpen, nil)
	}
	if len(r.active) > 0 {
		r.mu.Unlock()
		return validationError("Finish", r.id, ErrRunHasActiveOperations, nil)
	}
	r.state = runFinishing
	r.mu.Unlock()

	cleanup, cancel := cleanupContext(ctx)
	err = r.events.commit(cleanup, ExecutionEvent{Kind: EventRunFinished, Payload: payload}, FailureStageRunFinish)
	cancel()
	r.mu.Lock()
	r.state = runFinished
	if err != nil {
		r.state = runFinishFailed
	}
	r.active = nil
	r.parent = nil
	r.events.recorder = nil
	r.mu.Unlock()
	r.scope.unregister(r)
	return err
}

type operationState uint8

const (
	opStarting operationState = iota
	opRunning
	opFinalizing
	opSucceeded
	opFailed
)

type operation struct {
	response ModelResponse
	start    callStart
	history  *historicalCall
	run      *Run
	id       string
	ctx      context.Context
	cleanup  func()
	state    operationState // protected by run.mu
}

var errOperationClosed = errors.New("operation is not running")

// beginOperation reserves an active slot before writing the domain Started event.
func (r *Run) beginOperation(ctx context.Context, started ExecutionEvent) (*operation, error) {
	if ctx == nil || started.Kind == "" {
		return nil, validationError("beginOperation", r.id, ErrInvalidConfig, nil)
	}
	op := &operation{run: r, id: newID()}
	r.mu.Lock()
	if r.state != runOpen {
		r.mu.Unlock()
		return nil, validationError("beginOperation", r.id, ErrRunNotOpen, nil)
	}
	parent := r.parent
	r.active[op.id] = op
	r.mu.Unlock()

	child, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(parent, func() { cancel(context.Cause(parent)) })
	op.ctx = child
	op.cleanup = func() { stop(); cancel(nil) }
	err := parent.Err()
	if err == nil {
		err = child.Err()
	}
	if err == nil {
		started.CallID = op.id
		err = r.events.commit(child, started, FailureStageStartedRecording)
	}
	if err != nil {
		op.release(opFailed)
		return nil, err
	}
	r.mu.Lock()
	op.state = opRunning
	r.mu.Unlock()
	return op, nil
}

// finish keeps the slot until recording and cancellation cleanup have finished.
func (op *operation) finish(finished ExecutionEvent, executionErr error) error {
	r := op.run
	r.mu.Lock()
	if op.state != opRunning || r.active[op.id] != op {
		r.mu.Unlock()
		return errOperationClosed
	}
	op.state = opFinalizing
	r.mu.Unlock()

	ctx, cancel := cleanupContext(op.ctx)
	finished.CallID = op.id
	err := r.events.commit(ctx, finished, FailureStageFinishedRecording)
	cancel()
	if err != nil || executionErr != nil {
		op.release(opFailed)
		return errors.Join(executionErr, err)
	}
	op.release(opSucceeded)
	return nil
}

func (op *operation) release(state operationState) {
	op.cleanup()
	r := op.run
	r.mu.Lock()
	defer r.mu.Unlock()
	op.state = state
	if record := r.models[op.id]; record != nil {
		record.state = state
		if state == opSucceeded {
			record.response = op.response
		}
	}
	delete(r.active, op.id)
}
