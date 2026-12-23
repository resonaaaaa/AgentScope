package evaluate

import "github.com/resonaaaaa/AgentScope/trace"

// Evaluate checks all rules in declaration order. Credentials only affect display labels.
func Evaluate(trace trace.Trace, rules RuleSet, credentials ...string) (EvalResult, error) {
	if len(rules.rules) == 0 {
		return EvalResult{}, ErrInvalidRules
	}
	f, err := prepare(trace, credentials)
	if err != nil {
		return EvalResult{}, err
	}
	result := EvalResult{RunID: f.display(trace.RunID), RecordingStatus: "incomplete",
		Results: make([]RuleResult, len(rules.rules))}
	if f.complete {
		result.RecordingStatus = "complete"
	}
	for i, r := range rules.rules {
		res := &result.Results[i]
		res.ID, res.Type, res.Tool = f.display(r.id), r.kind, f.display(r.tool)
		res.Issues = []Issue{}
		switch r.kind {
		case ToolRequired, ToolForbidden, ToolCount, ToolArguments:
			r.checkTool(f, res)
		case BudgetTools, BudgetModelCalls, BudgetTotalTokens:
			r.checkBudget(f, res)
		default:
			r.checkRun(f, res)
		}
	}
	return result, nil
}

func (r *RuleResult) fail(at Location, expected, actual, message string) {
	r.Issues = append(r.Issues, Issue{AssertionFailed, at, expected, actual, message})
}

func (r *RuleResult) insufficient(at Location, expected, actual, gap string) {
	at.Gap = gap
	r.Issues = append(r.Issues, Issue{InsufficientEvidence, at, expected, actual, gap})
}
