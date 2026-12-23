package agentscope

import (
	"errors"
)

type historicalCall struct {
	seq, endSeq uint64
	id          string
	start       callStart
	end         *callEnd
	chunks      []Chunk
}
type replaySession struct {
	options RunOptions
	outcome *RunOutcome
	last    uint64
	order   []*historicalCall
	calls   map[identity]*historicalCall
}

func indexHistory(runID string, events []ExecutionEvent) (*replaySession, error) {
	if runID == "" || len(events) == 0 || events[0].Kind != EventRunStarted {
		return nil, ErrReplayIntegrity
	}
	s := &replaySession{calls: make(map[identity]*historicalCall)}
	byID := make(map[string]*historicalCall)
	seen := make(map[string]bool)
	for i, e := range events {
		if e.RunID != runID || e.Sequence != uint64(i+1) || e.EventID == "" || seen[e.EventID] || e.At.IsZero() {
			return nil, ErrReplayIntegrity
		}
		seen[e.EventID] = true
		switch e.Kind {
		case EventRunStarted, EventRunFinished:
			if ValidateEvent(e) != nil || e.Kind == EventRunFinished && i != len(events)-1 {
				return nil, ErrReplayIntegrity
			}
			if i == 0 {
				decode(e.Payload, &s.options)
			} else {
				s.last = e.Sequence
				decode(e.Payload, &s.outcome)
			}
		case EventModelCallStarted, EventToolCallStarted:
			var start callStart
			if e.CallID == "" || byID[e.CallID] != nil || !decode(e.Payload, &start) || !start.valid(e.Kind == EventModelCallStarted) {
				return nil, ErrReplayIntegrity
			}
			if s.calls[start.Identity] != nil {
				return nil, errors.Join(ErrReplayIntegrity, ErrReplayAmbiguous)
			}
			call := &historicalCall{seq: e.Sequence, id: e.CallID, start: start}
			byID[e.CallID] = call
			s.calls[start.Identity] = call
			s.order = append(s.order, call)
		case EventModelCallFinished, EventToolCallFinished, EventModelStreamChunk:
			if byID[e.CallID] == nil {
				return nil, ErrReplayIntegrity
			}
		default:
			return nil, ErrReplayIntegrity
		}
	}
	for _, e := range events {
		call := byID[e.CallID]
		switch e.Kind {
		case EventToolCallStarted:
			id := call.start.Identity
			if id.Origin == ToolCallOriginModel {
				parent := byID[id.SourceModelCallID]
				if parent == nil || parent.end == nil || parent.end.Response == nil || !matchesDeclaration(*parent.end.Response, id.ToolCallID, ToolCallRequest{call.start.Name, call.start.Arguments}) {
					return nil, ErrReplayIntegrity
				}
			}
		case EventModelStreamChunk:
			var chunk Chunk
			if !call.start.Stream || call.end != nil || !decode(e.Payload, &chunk) {
				return nil, ErrReplayIntegrity
			}
			call.chunks = append(call.chunks, chunk)
		case EventModelCallFinished, EventToolCallFinished:
			var end callEnd
			if call.end != nil || (call.start.Request != nil) != (e.Kind == EventModelCallFinished) || !decode(e.Payload, &end) || !end.valid(call.start) {
				return nil, ErrReplayIntegrity
			}
			call.end = &end
			call.endSeq = e.Sequence
		}
	}
	return s, nil
}
