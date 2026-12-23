package agentscope

import (
	"bytes"
	"context"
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
			var mismatch error = ErrReplayMismatch
			if r.options.StrictReplay {
				path := mismatchPath(history, saved)
				r.mu.Lock()
				mismatch = r.diverge(path)
				r.mu.Unlock()
			}
			r.reject(info.Kind, RejectMismatch)
			return nil, mismatch
		}
		if history.end == nil {
			r.reject(info.Kind, RejectIncomplete)
			return nil, ErrRecordingIntegrity
		}
	}
	op, err := r.beginCall(ctx, event, info, id, history)
	if err != nil {
		return nil, err
	}
	op.start = saved
	op.history = history
	return op, nil
}
