package agentscope

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
)

const (
	EventModelCallStarted  = "model_call_started"
	EventModelStreamChunk  = "model_stream_chunk"
	EventModelCallFinished = "model_call_finished"
	EventToolCallStarted   = "tool_call_started"
	EventToolCallFinished  = "tool_call_finished"
)

type identity struct {
	Kind              string
	Origin            ToolCallOrigin
	Key               string
	SourceModelCallID string
	ToolCallID        string
}
type callStart struct {
	Identity  identity
	Request   *ModelRequest
	Stream    bool
	Name      string
	Arguments []byte
}
type callEnd struct {
	Identity  identity
	Response  *ModelResponse
	Arguments [][]byte
	Result    *ToolResult
	Failure   *recordedFailure
}

type historicalCall struct {
	id     string
	start  callStart
	end    *callEnd
	chunks []Chunk
}
type replaySession struct {
	calls map[identity]*historicalCall
}

func encoded(kind string, v any) ExecutionEvent {
	data, err := json.Marshal(v)
	if err != nil {
		return ExecutionEvent{}
	}
	return ExecutionEvent{Kind: kind, Payload: data}
}
func sameResult(a, b callEnd) bool {
	return bytes.Equal(encoded("", a).Payload, encoded("", b).Payload)
}

// SDK payloads are emitted in a canonical representation. Reject unknown,
// duplicate and missing fields, including nested ones, on import.
func decode(data []byte, v any) bool {
	if json.Unmarshal(data, v) != nil {
		return false
	}
	encoded, err := json.Marshal(v)
	return err == nil && bytes.Equal(data, encoded)
}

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

func (s callStart) valid(model bool) bool {
	id := s.Identity
	if model {
		return id == (identity{Kind: "model", Key: id.Key}) && strings.TrimSpace(id.Key) != "" && s.Request != nil && s.Name == "" && s.Arguments == nil
	}
	if s.Request != nil || s.Stream || strings.TrimSpace(s.Name) == "" || !objectJSON(s.Arguments) || id.Kind != "tool" {
		return false
	}
	switch id.Origin {
	case ToolCallOriginModel:
		return id.SourceModelCallID != "" && id.ToolCallID != "" && id.Key == ""
	case ToolCallOriginDirect:
		return id.SourceModelCallID == "" && id.ToolCallID == "" && strings.TrimSpace(id.Key) != ""
	}
	return false
}

func (end *callEnd) valid(start callStart) bool {
	if start.Request == nil {
		if end.Identity != start.Identity || end.Response != nil || end.Arguments != nil {
			return false
		}
		if end.Result != nil {
			if end.Result.Error == nil && len(end.Result.Output) == 0 {
				return false
			}
			_, err := normalizeTool(*end.Result, nil)
			return err == nil && end.Failure == nil
		}
	} else {
		if end.Identity != (identity{}) || end.Result != nil {
			return false
		}
		if end.Response != nil {
			calls := end.Response.Message.ToolCalls
			if end.Failure != nil || len(calls) != len(end.Arguments) {
				return false
			}
			for i, raw := range end.Arguments {
				compact, err := json.Marshal(json.RawMessage(raw))
				if err != nil || !bytes.Equal(compact, calls[i].Arguments) {
					return false
				}
				calls[i].Arguments = raw
			}
			return validResponse(*end.Response)
		}
	}
	if end.Failure == nil || end.Failure.Code == "" || end.Arguments != nil {
		return false
	}
	switch end.Failure.Stage {
	case FailureStageToolExecution:
		return start.Request == nil
	case FailureStageModelExecution:
		return start.Request != nil
	case FailureStageModelStreamRecv, FailureStageChunkRecording, FailureStageResponseAssembly:
		return start.Stream
	}
	return false
}

// ValidateEvent checks the local wire contract on append. Snapshot validation
// additionally checks relationships between events across the whole run.
func ValidateEvent(e ExecutionEvent) error {
	if e.RunID == "" || e.EventID == "" || e.Sequence == 0 || e.At.IsZero() || (e.Sequence == 1) != (e.Kind == EventRunStarted) {
		return ErrReplayIntegrity
	}
	if (e.CallID == "") != (e.Kind == EventRunStarted || e.Kind == EventRunFinished) {
		return ErrReplayIntegrity
	}
	switch e.Kind {
	case EventRunStarted:
		var opts RunOptions
		if !decode(e.Payload, &opts) || opts.ReplaySourceRunID != "" {
			return ErrReplayIntegrity
		}
		for key := range opts.Metadata {
			if strings.TrimSpace(key) == "" {
				return ErrReplayIntegrity
			}
		}
	case EventRunFinished:
		var outcome RunOutcome
		if !decode(e.Payload, &outcome) || !outcome.valid() {
			return ErrReplayIntegrity
		}
	case EventModelCallStarted, EventToolCallStarted:
		var start callStart
		if !decode(e.Payload, &start) || !start.valid(e.Kind == EventModelCallStarted) {
			return ErrReplayIntegrity
		}
	case EventModelStreamChunk:
		if !decode(e.Payload, new(Chunk)) {
			return ErrReplayIntegrity
		}
	case EventModelCallFinished, EventToolCallFinished:
		var end callEnd
		if !decode(e.Payload, &end) {
			return ErrReplayIntegrity
		}
		start := callStart{Identity: end.Identity}
		if e.Kind == EventModelCallFinished {
			start.Request = &ModelRequest{}
			start.Stream = true
		}
		if !end.valid(start) {
			return ErrReplayIntegrity
		}
	default:
		return ErrReplayIntegrity
	}
	return nil
}

// ValidateEvents accepts partial runs while rejecting invalid identities and ordering.
func ValidateEvents(runID string, events []ExecutionEvent) error {
	_, err := indexHistory(runID, events)
	return err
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
		case EventModelCallStarted, EventToolCallStarted:
			var start callStart
			if e.CallID == "" || byID[e.CallID] != nil || !decode(e.Payload, &start) || !start.valid(e.Kind == EventModelCallStarted) {
				return nil, ErrReplayIntegrity
			}
			if s.calls[start.Identity] != nil {
				return nil, errors.Join(ErrReplayIntegrity, ErrReplayAmbiguous)
			}
			call := &historicalCall{id: e.CallID, start: start}
			byID[e.CallID] = call
			s.calls[start.Identity] = call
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
		}
	}
	return s, nil
}
