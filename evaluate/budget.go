package evaluate

import (
	"fmt"

	"github.com/resonaaaaa/AgentScope/inspect"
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
	if r.kind == BudgetModelCalls {
		result.Observation = &Observation{Observed: int64(f.summary.ModelCalls)}
		checkMaximum(f, result, f.models, r.max, "model_calls")
		return
	}
	tokens := f.summary.Tokens
	result.Observation = &Observation{Max: &r.max, Observed: tokens.TotalTokens, Tokens: &tokens, MissingUsage: f.missing}
	expected := fmt.Sprintf("at most %d tokens", r.max)
	actual := fmt.Sprintf("%d reported tokens", tokens.TotalTokens)
	at := Location{Path: "total_tokens"}
	if tokens.TotalTokens > r.max {
		result.fail(at, expected, actual, "reported tokens exceed the limit")
		return
	}
	if tokens.Status != inspect.TokenUsageComplete {
		if len(f.missing) == 0 {
			result.insufficient(at, expected, actual, "no model usage observed")
		}
		for _, missing := range f.missing {
			result.insufficient(missing, expected, actual, "model usage is missing")
		}
	}
	if !f.complete {
		result.insufficient(at, expected, actual, "recording tail is missing")
	}
}
