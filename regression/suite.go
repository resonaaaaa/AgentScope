package regression

import (
	"context"
	"errors"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

// Resolution contains raw recording data and its format, if loaded from a file.
type Resolution struct {
	Events []agentscope.ExecutionEvent
	Format snapshotfile.Format
}

type ResolveSnapshot func(context.Context, Source) (Resolution, error)

// Run evaluates cases in declaration order and retains case-level failures.
func (s Suite) Run(ctx context.Context, resolve ResolveSnapshot, credentials ...string) (SuiteResult, error) {
	if len(s.cases) == 0 || ctx == nil || resolve == nil {
		return SuiteResult{}, errors.New("suite run requires a compiled suite, context and resolver")
	}
	result := SuiteResult{Cases: make([]CaseResult, 0, len(s.cases))}
	for _, c := range s.cases {
		item := s.runCase(ctx, c, resolve, credentials)
		result.Cases = append(result.Cases, item)
	}
	return result, nil
}

func (s Suite) runCase(ctx context.Context, c suiteCase, resolve ResolveSnapshot, credentials []string) CaseResult {
	result := CaseResult{ID: snapshotfile.DisplayText(c.id, credentials...)}
	if err := ctx.Err(); err != nil {
		return caseFailure(result, "candidate", err)
	}
	candidate, err := resolve(ctx, c.candidate)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return caseFailure(result, "candidate", err)
	}
	if c.candidate.Kind == SnapshotSource && candidate.Format == "" {
		return caseFailure(result, "candidate", errSourceFormat)
	}
	var baseline LoadBaseline
	if c.baseline != nil {
		baseline = func(ctx context.Context) (Resolution, error) {
			resolved, err := resolve(ctx, *c.baseline)
			if err == nil && c.baseline.Kind == SnapshotSource && resolved.Format == "" {
				return Resolution{}, errSourceFormat
			}
			return resolved, err
		}
	}
	return EvaluateCase(ctx, c.id, candidate, &c.rules, baseline, credentials...)
}
