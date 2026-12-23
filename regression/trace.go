package regression

import (
	"context"
	"errors"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/analysis/diff"
	"github.com/resonaaaaa/AgentScope/analysis/evaluate"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/trace"
)

var errSourceFormat = errors.New("use an original Replay Snapshot")

// LoadBaseline resolves a baseline after the candidate evaluation is available.
type LoadBaseline func(context.Context) (Resolution, error)

// EvaluateCase evaluates a raw candidate and optionally compares it with a baseline.
// A nil rule set allows a Go helper to report execution or comparison alone.
func EvaluateCase(ctx context.Context, id string, candidate Resolution, rules *evaluate.RuleSet, baseline LoadBaseline, credentials ...string) CaseResult {
	result := CaseResult{ID: snapshotfile.DisplayText(id, credentials...), Status: Passed}
	if ctx == nil {
		return caseFailure(result, "candidate", errors.New("context is required"))
	}
	if err := ctx.Err(); err != nil {
		return caseFailure(result, "candidate", err)
	}
	right, err := build(candidate)
	if err != nil {
		return caseFailure(result, "candidate", err)
	}
	if rules != nil {
		evaluated, err := evaluate.Evaluate(right, *rules, credentials...)
		if err != nil {
			return caseFailure(result, "evaluation", err)
		}
		result.Evaluation = &evaluated
		if !evaluated.Passed() {
			result.Status = Insufficient
			for _, rule := range evaluated.Results {
				for _, issue := range rule.Issues {
					if issue.Reason == evaluate.AssertionFailed {
						result.Status = Failed
					}
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return caseFailure(result, "evaluation", err)
	}
	if baseline == nil {
		return result
	}
	source, err := baseline(ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return caseFailure(result, "baseline", err)
	}
	left, err := build(source)
	if err != nil {
		return caseFailure(result, "baseline", err)
	}
	report, err := diff.Compare(left, right)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return caseFailure(result, "diff", err)
	}
	result.Diff = &Comparison{report, report.ChangeCount(), report.FirstDivergence()}
	return result
}

func build(r Resolution) (trace.Trace, error) {
	if r.Format != "" && r.Format != snapshotfile.ReplaySnapshot {
		return trace.Trace{}, errSourceFormat
	}
	if len(r.Events) == 0 {
		return trace.Trace{}, agentscope.ErrReplayIntegrity
	}
	return trace.FromEvents(r.Events[0].RunID, r.Events)
}

func caseFailure(result CaseResult, stage string, err error) CaseResult {
	result.Status = Error
	detail := CaseError{Stage: stage, Kind: "execution", Message: "case stage could not be completed"}
	switch {
	case errors.Is(err, context.Canceled):
		detail.Kind, detail.Message = "canceled", "case canceled"
	case errors.Is(err, context.DeadlineExceeded):
		detail.Kind, detail.Message = "timeout", "case deadline exceeded"
	case errors.Is(err, errSourceFormat):
		detail.Kind, detail.Message = "source_format", errSourceFormat.Error()
	case errors.Is(err, agentscope.ErrRunNotFound):
		detail.Kind, detail.Message = "run_not_found", "stored run not found"
	case errors.Is(err, snapshotfile.ErrInvalidFile), errors.Is(err, snapshotfile.ErrFileTooLarge):
		detail.Kind, detail.Message = "invalid_file", "snapshot file failed validation"
	case errors.Is(err, agentscope.ErrReplayIntegrity), errors.Is(err, evaluate.ErrInvalidTrace), errors.Is(err, diff.ErrInvalidTrace):
		detail.Kind, detail.Message = "invalid_trace", "recording failed trace validation"
	case errors.Is(err, diff.ErrTooLarge):
		detail.Kind, detail.Message = "diff_limit", "comparison exceeds the supported size"
	case stage == "candidate" || stage == "baseline":
		detail.Kind, detail.Message = "read", "could not read the recording"
	}
	result.Error = &detail
	return result
}
