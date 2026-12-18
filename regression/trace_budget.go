package regression

import (
	"context"

	analysis "github.com/resonaaaaa/AgentScope/analysis/evaluate"
	"github.com/resonaaaaa/AgentScope/trace"
)

// TraceCase accepts either version via a validated loader. Its index in the
// result is the index in the input. No payload or loader error text is printed.
type TraceCase struct {
	Load   func(context.Context) (trace.Trace, error)
	Budget analysis.Budget
}
type TraceResults []analysis.Verdict

func CheckTraces(ctx context.Context, cases []TraceCase) TraceResults {
	out := make(TraceResults, len(cases))
	for i, c := range cases {
		out[i].Status = "error"
		if ctx.Err() != nil || c.Load == nil {
			continue
		}
		tr, err := c.Load(ctx)
		if err != nil || ctx.Err() != nil {
			continue
		}
		out[i] = analysis.CheckBudget(tr, c.Budget)
	}
	return out
}

// ExitCode is specific to trace budgets. Insufficient evidence never passes.
func (r TraceResults) ExitCode() int {
	if len(r) == 0 {
		return 2
	}
	status := 0
	for _, v := range r {
		switch v.Status {
		case "passed":
		case "failed", "insufficient_evidence":
			status = 1
		default:
			return 3
		}
	}
	return status
}
