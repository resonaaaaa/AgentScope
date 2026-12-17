package replay

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

// ReplayToolExecutor returns recorded results for one named tool.
type ReplayToolExecutor struct {
	name    string
	session *Session
}

var _ agentscope.LegacyToolExecutor = (*ReplayToolExecutor)(nil)

func NewReplayToolExecutor(name string, session *Session) (*ReplayToolExecutor, error) {
	if session == nil || name == "" || strings.TrimSpace(name) != name {
		return nil, invalidRecording("", 0, "replay tool requires a session and a valid name")
	}
	return &ReplayToolExecutor{name: name, session: session}, nil
}

func (t *ReplayToolExecutor) Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
	if t == nil {
		return nil, invalidRecording("", 0, "replay tool executor is nil")
	}
	started, err := t.session.nextCallStarted(ctx, recording.EventToolCallStarted)
	if err != nil {
		return nil, err
	}
	if diff := MatchToolCall(started.RunID, started.Sequence, started.ToolName, started.ToolInput, t.name, arguments); diff != nil {
		return nil, requestMismatch(diff)
	}
	finished, err := t.session.consumeCallResult(ctx, started.CallID)
	if err != nil {
		return nil, err
	}
	return finished.ToolOutput, nil
}
