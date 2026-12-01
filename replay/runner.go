package replay

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

// ReplayResult carries the reproduced Agent result, including a historical failure.
type ReplayResult struct {
	Output   agentscope.Message
	AgentErr error
}

// ConfigComparer checks the current configuration against the recorded snapshot.
type ConfigComparer func(recordedConfig json.RawMessage) error

// ReplayRun executes the supplied Agent loop and checks its recorded outcome.
func ReplayRun(ctx context.Context, session *Session, input string, compareConfig ConfigComparer, execute func(context.Context) (agentscope.Message, error)) (ReplayResult, error) {
	if ctx == nil || session == nil || compareConfig == nil || execute == nil {
		return ReplayResult{}, invalidRecording("", 0, "replay requires a context, session, config comparer, and execution function")
	}
	if err := ctx.Err(); err != nil {
		return ReplayResult{}, err
	}
	run := session.Run()
	if diff := matchString("input", run.Input, input); diff != nil {
		diff.RunID = run.ID
		return ReplayResult{}, &ReplayError{Kind: ErrKindInputMismatch, RunID: run.ID, Mismatch: diff}
	}
	if err := compareConfig(run.Config); err != nil {
		return ReplayResult{}, &ReplayError{Kind: ErrKindConfigMismatch, RunID: run.ID, Message: "agent configuration differs", Cause: err}
	}
	if err := session.ConsumeRunStarted(); err != nil {
		return ReplayResult{}, err
	}

	output, agentErr := execute(ctx)
	var replayErr *ReplayError
	if errors.As(agentErr, &replayErr) {
		return ReplayResult{}, replayErr
	}
	if err := verifyOutcome(run, uint64(len(session.events)), output, agentErr); err != nil {
		return ReplayResult{}, err
	}
	if err := session.ConsumeRunFinished(); err != nil {
		return ReplayResult{}, err
	}
	if err := session.VerifyExhausted(); err != nil {
		return ReplayResult{}, err
	}
	return ReplayResult{Output: output, AgentErr: agentErr}, nil
}

func verifyOutcome(run recording.Run, sequence uint64, output agentscope.Message, agentErr error) error {
	switch run.Status {
	case recording.RunSucceeded:
		if agentErr != nil {
			return &ReplayError{Kind: ErrKindResultMismatch, RunID: run.ID, Sequence: sequence, Message: "expected a successful run", Cause: agentErr}
		}
		if diff := matchMessage("output", *run.Output, output); diff != nil {
			diff.RunID, diff.Sequence = run.ID, sequence
			return &ReplayError{Kind: ErrKindResultMismatch, RunID: run.ID, Sequence: sequence, Mismatch: diff}
		}
	case recording.RunFailed:
		actual := recording.RecordError(agentErr)
		if actual == nil || actual.Kind != run.Error.Kind || actual.Code != run.Error.Code {
			return &ReplayError{Kind: ErrKindResultMismatch, RunID: run.ID, Sequence: sequence, Message: "agent error kind or code differs", Cause: agentErr}
		}
	}
	return nil
}
