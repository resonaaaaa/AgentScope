package evaluate

import (
	"fmt"
)

func checkMaximum(f *facts, result *RuleResult, indices []int, max int64, path string) {
	result.Observation.Max = &max
	expected, actual := fmt.Sprintf("at most %d calls", max), fmt.Sprintf("%d calls", len(indices))
	if int64(len(indices)) > max {
		result.fail(f.stepLocation(indices[max], path), expected, actual, "call limit exceeded")
	} else if !f.complete {
		result.insufficient(Location{Path: path}, expected, actual, "recording tail is missing")
	}
}

func (r compiledRule) checkBudget(f *facts, result *RuleResult) {
	if r.kind == BudgetTools {
		v := CheckBudget(f.trace, Budget{MaxTools: &r.max})
		result.Observation = &Observation{Observed: int64(len(v.ToolStarts)), Max: &r.max}
		switch v.Status {
		case "failed":
			result.fail(Location{Path: "tool_calls", StartedSequence: v.ToolStarts[r.max]}, "within limit", "over limit", "tool limit exceeded")
		case "insufficient_evidence":
			result.insufficient(Location{Path: "tool_calls"}, "within limit", "unknown", "incomplete recording")
		}
		return
	}
	b := Budget{}
	if r.kind == BudgetModelCalls {
		b.MaxModels = &r.max
	} else {
		b.MaxTokens = &r.max
	}
	v := CheckBudget(f.trace, b)
	if r.kind == BudgetModelCalls {
		result.Observation = &Observation{Observed: int64(len(v.ModelStarts)), Max: &r.max}
		if v.Status != "passed" {
			checkMaximum(f, result, f.models, r.max, "model_calls")
		}
		return
	}
	result.Observation = &Observation{Max: &r.max, Observed: v.Usage.Confirmed, Tokens: &v.Usage, MissingUsage: f.missing}
	at := Location{Path: "total_tokens"}
	expected, actual := fmt.Sprintf("at most %d tokens", r.max), fmt.Sprintf("%d confirmed tokens", v.Usage.Confirmed)
	switch v.Status {
	case "failed":
		result.fail(at, expected, actual, "confirmed tokens exceed the limit")
	case "insufficient_evidence":
		if len(f.missing) > 0 {
			at = f.missing[0]
		}
		result.insufficient(at, expected, actual, "incomplete usage or recording")
	}
}
