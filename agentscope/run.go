package agentscope

import (
	"context"
	"encoding/json"
	"errors"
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
	observation RunObservation
	mode        Mode
	history     *replaySession
	first       *Divergence
	used        map[identity]bool
	models      map[string]*modelRecord
	id          string
	scope       *Scope
	parent      context.Context
	options     RunOptions
	mu          sync.Mutex
	state       runState
	active      map[string]*operation
	events      eventCommitter
}

func (r *Run) ID() string { return r.id }

// Mode returns the execution mode fixed when the Run was created.
func (r *Run) Mode() Mode { return r.mode }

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
	if r.options.StrictReplay {
		err = r.checkFinish(outcome)
	}
	r.state = runFinishing
	r.mu.Unlock()

	cleanup, cancel := cleanupContext(ctx)
	if err == nil {
		err = r.events.commit(cleanup, ExecutionEvent{Kind: EventRunFinished, Payload: payload}, FailureStageRunFinish)
	}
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
	r.observeEnd(outcome.Status, FailureStageRunFinish, err)
	return err
}
