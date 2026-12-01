package recording

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

var callSequence atomic.Uint64

func nextCallID() string {
	return fmt.Sprintf("call-%d", callSequence.Add(1))
}

// RecordingModel records both boundaries of every model call.
type RecordingModel struct {
	model    agentscope.Model
	recorder Recorder
	runID    string
}

var _ agentscope.Model = (*RecordingModel)(nil)

func NewRecordingModel(model agentscope.Model, recorder Recorder, runID string) (*RecordingModel, error) {
	if model == nil || recorder == nil || !validName(runID) {
		return nil, errors.New("recording model requires model, recorder, and valid run ID")
	}
	return &RecordingModel{model: model, recorder: recorder, runID: runID}, nil
}

func (m *RecordingModel) Generate(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	if m == nil || m.model == nil || m.recorder == nil || ctx == nil {
		return agentscope.ModelResponse{}, errors.New("recording model is not configured")
	}
	callID := nextCallID()
	if err := m.recorder.Append(ctx, ExecutionEvent{
		RunID: m.runID, Kind: EventModelCallStarted, CallID: callID,
		At: time.Now().UTC(), ModelInput: &request,
	}); err != nil {
		return agentscope.ModelResponse{}, &WriteError{Stage: "model_call_started", Cause: err}
	}
	response, callErr := m.model.Generate(ctx, request)
	finished := ExecutionEvent{
		RunID: m.runID, Kind: EventModelCallFinished, CallID: callID,
		At: time.Now().UTC(), Error: RecordError(callErr),
	}
	if callErr == nil {
		finished.ModelOutput = &response
	}
	finishCtx, cancel := finalizeContext(ctx)
	defer cancel()
	if err := m.recorder.Append(finishCtx, finished); err != nil {
		return agentscope.ModelResponse{}, errors.Join(callErr, &WriteError{Stage: "model_call_finished", Cause: err})
	}
	if callErr != nil {
		return agentscope.ModelResponse{}, callErr
	}
	return response, nil
}
