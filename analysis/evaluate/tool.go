package evaluate

import "fmt"

func (r compiledRule) checkTool(f *facts, result *RuleResult) {
	indices := f.tools[r.tool]
	n := int64(len(indices))
	actual := fmt.Sprintf("%d calls", n)
	result.Observation = &Observation{Observed: n}
	switch r.kind {
	case ToolRequired:
		checkMinimum(f, result, n, 1)
	case ToolForbidden:
		for _, i := range indices {
			result.fail(f.stepLocation(i, "tool_name"), "0 calls", actual, "forbidden tool started")
		}
		if n == 0 && !f.complete {
			result.insufficient(Location{Path: "tool_name"}, "0 calls", actual, "recording tail is missing")
		}
	case ToolCount:
		if r.min >= 0 {
			checkMinimum(f, result, n, r.min)
		}
		if r.max >= 0 {
			checkMaximum(f, result, indices, r.max, "tool.count")
		}
	case ToolArguments:
		path := "tool_input" + r.path
		for _, i := range indices {
			if issue := r.checkJSON(f.toolInputs[i], f.stepLocation(i, path)); issue != nil {
				result.Issues = append(result.Issues, *issue)
			}
		}
		if !result.Passed() {
			return
		}
		at := Location{Path: f.display(path)}
		if !f.complete {
			result.insufficient(at, "all calls match", actual, "recording tail is missing")
		} else if n == 0 {
			result.fail(at, "at least one matching call", actual, "no tool input to check")
		}
	}
}

func checkMinimum(f *facts, result *RuleResult, n, min int64) {
	result.Observation.Min = &min
	if n >= min {
		return
	}
	at := Location{Path: "tool.count"}
	expected, actual := fmt.Sprintf("at least %d calls", min), fmt.Sprintf("%d calls", n)
	if !f.complete {
		result.insufficient(at, expected, actual, "recording tail is missing")
	} else {
		result.fail(at, expected, actual, fmt.Sprintf("missing %d required calls", min-n))
	}
}
