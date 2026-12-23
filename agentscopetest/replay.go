package agentscopetest

import (
	"context"
	"errors"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func ReplayCase(ctx context.Context, c Case, source regression.Resolution) (regression.CaseResult, error) {
	result := regression.EvaluateCase(ctx, c.ID, source, c.Rules, c.Baseline, c.Credentials...)
	if err := resultError(result); err != nil {
		return result, err
	}
	if c.Execute == nil {
		return helperError(result, "replay", as.ErrInvalidConfig, "agent required")
	}
	s, err := as.NewScope(as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: history{source}})
	if err != nil {
		return result, err
	}
	defer s.Close()
	c.Options.StrictReplay = true
	c.Options.ReplaySourceRunID = source.Events[0].RunID
	run, err := s.StartRun(ctx, c.Options)
	if err == nil {
		err = run.Finish(ctx, c.Execute(ctx, run))
		if first := run.FirstDivergence(); first != nil {
			err = first
		}
	}
	report := &regression.ReplayReport{Passed: err == nil, RunID: snapshotfile.DisplayText(c.Options.ReplaySourceRunID, c.Credentials...)}
	result.Replay = report
	if err == nil {
		return result, nil
	}
	var d *as.Divergence
	switch {
	case errors.As(err, &d):
		report.Kind = "mismatch"
		report.Sequence = d.Sequence
		report.Field = d.Path
	case errors.Is(err, as.ErrInsufficientEvidence):
		report.Kind = "insufficient_evidence"
		result.Status = regression.Insufficient
		return result, nil
	default:
		return helperError(result, "replay", err, "replay failed")
	}
	result.Status = regression.Failed
	return result, nil
}

type history struct{ regression.Resolution }

func (h history) Snapshot(ctx context.Context, id string) ([]as.ExecutionEvent, error) {
	return h.Events, ctx.Err()
}
