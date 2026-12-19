// Package evaluate checks bounded, observable trace facts.
package evaluate

import "github.com/resonaaaaa/AgentScope/trace"

type Budget struct {
	MaxTokens *int64 `json:"max_tokens,omitempty"`
	MaxModels *int64 `json:"max_models,omitempty"`
	MaxTools  *int64 `json:"max_tools,omitempty"`
}
type Verdict struct {
	Status                  string
	Usage                   trace.UsageSummary
	ModelStarts, ToolStarts []uint64
	MissingRunEnd           bool
	MissingCallEnds         []uint64
}

// CheckBudget uses observed starts and confirmed lower bounds. An overrun
// remains provable even when the historical tail is missing.
func CheckBudget(t trace.Trace, b Budget) Verdict {
	v := Verdict{Status: "passed", Usage: t.Usage(), MissingRunEnd: t.End == nil}
	for _, s := range t.Steps {
		if s.Kind == "model" {
			v.ModelStarts = append(v.ModelStarts, s.Start.Sequence)
		} else {
			v.ToolStarts = append(v.ToolStarts, s.Start.Sequence)
		}
		if s.End == nil {
			v.MissingCallEnds = append(v.MissingCallEnds, s.Start.Sequence)
		}
	}
	if !t.Complete() || b.MaxTokens != nil && (v.Usage.Status != "complete" || v.Usage.Invalid) {
		v.Status = "insufficient_evidence"
	}
	if b.MaxTokens == nil && b.MaxModels == nil && b.MaxTools == nil {
		v.Status = "error"
	}
	for _, c := range []struct {
		max  *int64
		used int64
	}{{b.MaxTokens, v.Usage.Confirmed}, {b.MaxModels, int64(len(v.ModelStarts))}, {b.MaxTools, int64(len(v.ToolStarts))}} {
		if c.max == nil {
			continue
		}
		if *c.max < 0 {
			v.Status = "error"
			break
		}
		if c.used > *c.max {
			v.Status = "failed"
		}
	}
	return v
}
