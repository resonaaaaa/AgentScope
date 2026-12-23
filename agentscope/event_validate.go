package agentscope

import (
	"bytes"
	"encoding/json"
	"strings"
)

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
		if !decode(e.Payload, &opts) || !opts.valid() || opts.ReplaySourceRunID != "" {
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
