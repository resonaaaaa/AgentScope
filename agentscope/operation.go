package agentscope

import (
	"context"
	"errors"
	"time"
)

type operationState uint8

const (
	opStarting operationState = iota
	opRunning
	opFinalizing
	opSucceeded
	opFailed
)

type operation struct {
	observation *callObservation
	response    ModelResponse
	start       callStart
	history     *historicalCall
	run         *Run
	id          string
	ctx         context.Context
	cleanup     func()
	state       operationState // protected by run.mu
}

var errOperationClosed = errors.New("operation is not running")

// beginOperation reserves an active slot before writing the domain Started event.
func (r *Run) beginOperation(ctx context.Context, started ExecutionEvent) (*operation, error) {
	return r.beginCall(ctx, started, CallInfo{}, identity{}, nil)
}

func (r *Run) beginCall(ctx context.Context, started ExecutionEvent, info CallInfo, id identity, history *historicalCall) (*operation, error) {
	if ctx == nil || started.Kind == "" {
		r.reject(info.Kind, RejectInvalid)
		return nil, validationError("beginOperation", r.id, ErrInvalidConfig, nil)
	}
	op := &operation{run: r, id: newID()}
	r.mu.Lock()
	if r.state != runOpen {
		r.mu.Unlock()
		r.reject(info.Kind, RejectNotOpen)
		return nil, validationError("beginOperation", r.id, ErrRunNotOpen, nil)
	}
	// Reserve identity and the active slot together so Finish never sees a
	// consumed replay call that has not yet been admitted.
	reserve := id.Kind != "" && (id.Kind != "model" || id.Key != "")
	if reserve {
		if r.used[id] {
			if r.options.StrictReplay {
				r.diverge("call.duplicate")
			}
			r.mu.Unlock()
			r.reject(info.Kind, RejectDuplicate)
			if history != nil {
				return nil, ErrReplayAlreadyConsumed
			}
			if id.Kind == "model" {
				return nil, ErrModelInvocationAlreadyUsed
			}
			return nil, ErrToolInvocationAlreadyUsed
		}
		if r.options.StrictReplay && r.history.order[len(r.used)] != history {
			err := r.diverge("call.order")
			r.mu.Unlock()
			r.reject(info.Kind, RejectMismatch)
			return nil, err
		}
		r.used[id] = true
	}
	parent := r.parent
	r.active[op.id] = op
	r.mu.Unlock()

	child, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(parent, func() { cancel(context.Cause(parent)) })
	op.ctx = child
	op.cleanup = func() { stop(); cancel(nil) }
	op.observeStart(info)
	err := parent.Err()
	if err == nil {
		err = child.Err()
	}
	if err == nil {
		started.CallID = op.id
		err = r.events.commit(child, started, FailureStageStartedRecording)
		if op.observation != nil && failedWrite(err, FailureStageStartedRecording, op.id) {
			op.observation.summary.RecordingFailures.Started++
		}
	}
	if err != nil {
		if reserve && !errors.Is(err, ErrCommitUnknown) {
			r.mu.Lock()
			delete(r.used, id)
			r.mu.Unlock()
		}
		op.observeFailure(err, FailureStageStartedRecording)
		op.release(opFailed)
		op.observation.end()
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
	if err != nil && op.observation != nil {
		s := &op.observation.summary
		if failedWrite(err, FailureStageFinishedRecording, op.id) {
			s.RecordingFailures.Finished++
		}
		if s.FailureStage == "" {
			s.FailureStage = FailureStageFinishedRecording
		}
		s.Outcome = CallFailed
	}
	if err != nil || executionErr != nil {
		op.release(opFailed)
		return errors.Join(executionErr, err)
	}
	op.release(opSucceeded)
	return nil
}

func (op *operation) release(state operationState) {
	if op.observation != nil {
		op.observation.summary.EndedAt = time.Now()
	}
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
