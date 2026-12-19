// Package agentscopetest wires Agent execution into recording and replay regression tests.
package agentscopetest

import (
	"context"
	"errors"
	"io"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/replay"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type ExecuteAgent func(context.Context, string, agentscope.Model, *agentscope.LegacyToolRegistry) (agentscope.Message, error)

// ReplayCase matches current Agent calls and optionally evaluates the original replay evidence.
func ReplayCase(ctx context.Context, baseline io.Reader, input string, compareConfig replay.ConfigComparer, tools []agentscope.ToolDefinition, rules *evaluate.RuleSet, execute ExecuteAgent, credentials ...string) (regression.CaseResult, error) {
	result := regression.CaseResult{ID: "replay", Evidence: "replay_snapshot"}
	if compareConfig == nil || execute == nil {
		err := errors.New("replay requires a config comparer and an Agent")
		return helperError(result, "setup", err, "replay dependencies are incomplete")
	}
	loaded, err := (snapshotfile.Loader{}).Load(ctx, baseline)
	if err != nil {
		return helperError(result, "load", err, "could not load the replay snapshot")
	}
	if loaded.Format != snapshotfile.ReplaySnapshot {
		return helperError(result, "load", snapshotfile.ErrInvalidFile, "use an original Replay Snapshot")
	}
	result.ID = snapshotfile.DisplayText(loaded.Snapshot.Run.ID, credentials...)
	session, err := replay.NewSession(loaded.Snapshot.Run, loaded.Snapshot.Events)
	if err != nil {
		return replayError(result, err, credentials)
	}
	model, err := replay.NewReplayModel(session)
	if err != nil {
		return helperError(result, "setup", err, "could not configure replay model")
	}
	registry := &agentscope.LegacyToolRegistry{}
	for _, definition := range tools {
		executor, err := replay.NewReplayToolExecutor(definition.Name, session)
		if err == nil {
			err = registry.Register(agentscope.RegisteredTool{Definition: definition, Executor: executor})
		}
		if err != nil {
			return helperError(result, "setup", err, "could not register replay tool")
		}
	}
	_, err = replay.ReplayRun(ctx, session, input, compareConfig, func(ctx context.Context) (agentscope.Message, error) {
		return execute(ctx, input, model, registry)
	})
	if ctx.Err() != nil {
		return helperError(result, "replay", ctx.Err(), "replay context ended")
	}
	if err != nil {
		return replayError(result, err, credentials)
	}
	result = regression.EvaluateCase(ctx, loaded.Snapshot.Run.ID, regression.Resolution{Snapshot: loaded.Snapshot, Format: loaded.Format}, rules, nil, credentials...)
	result.Evidence = "replay_snapshot"
	result.Replay = &regression.ReplayReport{Passed: true, RunID: result.ID}
	return result, resultError(result)
}

func replayError(result regression.CaseResult, err error, credentials []string) (regression.CaseResult, error) {
	var failure *replay.ReplayError
	if !errors.As(err, &failure) {
		return helperError(result, "replay", err, "replay could not complete")
	}
	display := func(s string) string { return snapshotfile.DisplayText(s, credentials...) }
	report := &regression.ReplayReport{Kind: failure.Kind, RunID: display(failure.RunID), Sequence: failure.Sequence}
	if m := failure.Mismatch; m != nil {
		report.Field, report.Expected, report.Actual = display(m.Field), display(m.Expected), display(m.Actual)
	}
	result.Replay = report
	switch failure.Kind {
	case replay.ErrKindInputMismatch, replay.ErrKindConfigMismatch, replay.ErrKindRequestMismatch,
		replay.ErrKindUnexpectedCall, replay.ErrKindUnconsumedEvents, replay.ErrKindResultMismatch:
		result.Status = regression.Failed
		return result, err
	default:
		result, err = helperError(result, "replay", err, "strict replay could not execute")
		result.Error.Kind = string(failure.Kind)
		return result, err
	}
}
