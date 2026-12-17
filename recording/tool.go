package recording

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

// RecordingToolExecutor records one registered tool's execution boundaries.
type RecordingToolExecutor struct {
	name     string
	executor agentscope.LegacyToolExecutor
	recorder Recorder
	runID    string
}

var _ agentscope.LegacyToolExecutor = (*RecordingToolExecutor)(nil)

func validName(name string) bool {
	return strings.TrimSpace(name) != "" && strings.TrimSpace(name) == name
}

func NewRecordingToolExecutor(name string, executor agentscope.LegacyToolExecutor, recorder Recorder, runID string) (*RecordingToolExecutor, error) {
	if !validName(name) || !validName(runID) || executor == nil || recorder == nil {
		return nil, errors.New("recording tool requires name, executor, recorder, and valid run ID")
	}
	return &RecordingToolExecutor{name: name, executor: executor, recorder: recorder, runID: runID}, nil
}

func (t *RecordingToolExecutor) Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
	if t == nil || t.executor == nil || t.recorder == nil || ctx == nil {
		return nil, errors.New("recording tool is not configured")
	}
	callID := nextCallID()
	if err := t.recorder.Append(ctx, ExecutionEvent{
		RunID: t.runID, Kind: EventToolCallStarted, CallID: callID,
		At: time.Now().UTC(), ToolName: t.name, ToolInput: arguments,
	}); err != nil {
		return nil, &WriteError{Stage: "tool_call_started", Cause: err}
	}
	result, callErr := t.executor.Execute(ctx, arguments)
	finished := ExecutionEvent{
		RunID: t.runID, Kind: EventToolCallFinished, CallID: callID,
		At: time.Now().UTC(), ToolName: t.name, Error: RecordError(callErr),
	}
	if callErr == nil {
		finished.ToolOutput = result
	}
	finishCtx, cancel := finalizeContext(ctx)
	defer cancel()
	if err := t.recorder.Append(finishCtx, finished); err != nil {
		return nil, errors.Join(callErr, &WriteError{Stage: "tool_call_finished", Cause: err})
	}
	if callErr != nil {
		return nil, callErr
	}
	return result, nil
}
