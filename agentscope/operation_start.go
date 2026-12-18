package agentscope

import (
	"bytes"
	"context"
	"errors"
)

func (r *Run) startCall(ctx context.Context, start callStart, kind string) (*operation, error) {
	event := encoded(kind, start)
	var saved callStart
	if event.Kind == "" || !decode(event.Payload, &saved) {
		return nil, ErrInvalidConfig
	}
	id := start.Identity
	var history *historicalCall
	if r.history != nil {
		history = r.history.calls[id]
		if history == nil || !bytes.Equal(event.Payload, encoded(kind, history.start).Payload) {
			return nil, ErrReplayMismatch
		}
		if history.end == nil {
			return nil, ErrRecordingIntegrity
		}
	}
	reserve := id.Kind != "model" || id.Key != ""
	if reserve {
		r.mu.Lock()
		if r.used[id] {
			r.mu.Unlock()
			if history != nil {
				return nil, ErrReplayAlreadyConsumed
			}
			if id.Kind == "model" {
				return nil, ErrModelInvocationAlreadyUsed
			}
			return nil, ErrToolInvocationAlreadyUsed
		}
		r.used[id] = true
		r.mu.Unlock()
	}
	op, err := r.beginOperation(ctx, event)
	if err != nil {
		if reserve && !errors.Is(err, ErrCommitUnknown) {
			r.mu.Lock()
			delete(r.used, id)
			r.mu.Unlock()
		}
		return nil, err
	}
	op.start = saved
	op.history = history
	return op, nil
}
