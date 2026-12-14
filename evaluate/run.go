package evaluate

import (
	"strings"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/recording"
)

func (r compiledRule) checkRun(f *facts, result *RuleResult) {
	run := f.trace.Run
	path := "run.output.content"
	switch r.kind {
	case RunStatus:
		path = "run.status"
	case RunErrorKind:
		path = "run.error.kind"
	case RunErrorCode:
		path = "run.error.code"
	case OutputJSON:
		path += r.path
	}
	at := Location{Path: f.display(path)}
	expected := jsonvalue.Summary(r.expected)
	if run.FinishedAt == nil {
		result.insufficient(at, expected, "unknown", "run has no final result")
		return
	}
	switch r.kind {
	case RunStatus:
		if string(run.Status) != r.expected {
			result.fail(at, expected, string(run.Status), "final status differs")
		}
	case RunErrorKind, RunErrorCode:
		if run.Error == nil {
			if run.Status == recording.RunFailed && !f.complete && run.Output == nil {
				result.insufficient(at, expected, "unknown", "execution error was not recorded")
			} else {
				result.fail(at, expected, "absent", "run has no execution error")
			}
			return
		}
		actual := string(run.Error.Kind)
		if r.kind == RunErrorCode {
			actual = run.Error.Code
		}
		if actual != r.expected {
			result.fail(at, expected, jsonvalue.Summary(actual), "execution error field differs")
		}
	default:
		if run.Output == nil {
			if !f.complete && run.Error == nil {
				result.insufficient(at, expected, "unknown", "final output was not recorded")
			} else {
				result.fail(at, expected, "absent", "run has no output")
			}
			return
		}
		content := run.Output.Content
		switch r.kind {
		case OutputContains:
			if !strings.Contains(content, r.expected.(string)) {
				result.fail(at, expected, jsonvalue.Summary(content), "output does not contain the expected text")
			}
		case OutputRegex:
			if !r.pattern.MatchString(content) {
				result.fail(at, expected, jsonvalue.Summary(content), "output does not match the pattern")
			}
		case OutputJSON:
			if !f.validOutput {
				result.fail(at, expected, "invalid JSON", "output is not one unambiguous JSON value")
			} else if issue := r.checkJSON(f.output, at); issue != nil {
				result.Issues = append(result.Issues, *issue)
			}
		}
	}
}
