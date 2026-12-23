// Package agentscopetest runs cases through the production SDK.
package agentscopetest

import (
	"context"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/analysis/evaluate"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/storage/memory"
)

// ExecuteAgent returns the actual business outcome. The helper owns Finish.
type ExecuteAgent func(context.Context, *as.Run) as.RunOutcome
type Case struct {
	ID          string
	Options     as.RunOptions
	Execute     ExecuteAgent
	Rules       *evaluate.RuleSet
	Baseline    regression.LoadBaseline
	Credentials []string
}

func RecordCase(ctx context.Context, c Case) (regression.Resolution, regression.CaseResult, error) {
	store := memory.New()
	result := regression.CaseResult{ID: snapshotfile.DisplayText(c.ID, c.Credentials...), Status: regression.Error}
	var source regression.Resolution
	if c.Execute == nil {
		return source, result, as.ErrInvalidConfig
	}
	s, err := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: store})
	if err != nil {
		return source, result, err
	}
	defer s.Close()
	run, err := s.StartRun(ctx, c.Options)
	if err != nil {
		return source, result, err
	}
	if err = run.Finish(ctx, c.Execute(ctx, run)); err != nil {
		return source, result, err
	}
	source.Events, err = store.Snapshot(context.WithoutCancel(ctx), run.ID())
	if err != nil {
		return source, result, err
	}
	result = regression.EvaluateCase(ctx, c.ID, source, c.Rules, c.Baseline, c.Credentials...)
	return source, result, resultError(result)
}
