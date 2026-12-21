package agentscope

import (
	"bytes"
	"context"
	"errors"
)

func (r *Run) startCall(ctx context.Context, start callStart, kind string, source string) (*operation, error) {
	info := CallInfo{Kind: CallKind(start.Identity.Kind), Stream: start.Stream, SourceCallID: source}
	event := encoded(kind, start)
	var saved callStart
	if event.Kind == "" || !decode(event.Payload, &saved) {
		r.reject(info.Kind, RejectInvalid)
		return nil, ErrInvalidConfig
	}
	id := start.Identity
	var history *historicalCall
	if r.history != nil {
		history = r.history.calls[id]
		if history == nil || !bytes.Equal(event.Payload, encoded(kind, history.start).Payload) {
			r.reject(info.Kind, RejectMismatch)
			return nil, ErrReplayMismatch
		}
		if history.end == nil {
			r.reject(info.Kind, RejectIncomplete)
			return nil, ErrRecordingIntegrity
		}
	}
	reserve := id.Kind != "model" || id.Key != ""
	if reserve {
		r.mu.Lock()
		if r.used[id] {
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
		r.used[id] = true
		r.mu.Unlock()
	}
	op, err := r.beginCall(ctx, event, info)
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
