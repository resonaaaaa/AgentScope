package replay

import (
	"context"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

// ReplayModel returns recorded responses for matching model requests.
type ReplayModel struct {
	session *Session
}

var _ agentscope.Model = (*ReplayModel)(nil)

func NewReplayModel(session *Session) (*ReplayModel, error) {
	if session == nil {
		return nil, invalidRecording("", 0, "replay model requires a session")
	}
	return &ReplayModel{session: session}, nil
}

func (m *ReplayModel) Generate(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	if m == nil {
		return agentscope.ModelResponse{}, invalidRecording("", 0, "replay model is nil")
	}
	started, err := m.session.nextCallStarted(ctx, recording.EventModelCallStarted)
	if err != nil {
		return agentscope.ModelResponse{}, err
	}
	if started.ModelInput == nil {
		return agentscope.ModelResponse{}, invalidRecording(started.RunID, started.Sequence, "recorded model request is missing")
	}
	if diff := MatchModelRequest(started.RunID, started.Sequence, *started.ModelInput, request); diff != nil {
		return agentscope.ModelResponse{}, requestMismatch(diff)
	}
	finished, err := m.session.consumeCallResult(ctx, started.CallID)
	if err != nil {
		return agentscope.ModelResponse{}, err
	}
	return *finished.ModelOutput, nil
}
