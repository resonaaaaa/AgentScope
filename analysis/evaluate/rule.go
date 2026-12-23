// Package evaluate checks built-in rules against a recorded trace.
package evaluate

import (
	"encoding/json"
	"errors"
	"regexp"
)

type RuleType string

const (
	RunStatus         RuleType = "run.status"
	RunErrorKind      RuleType = "run.error_kind"
	RunErrorCode      RuleType = "run.error_code"
	OutputContains    RuleType = "output.contains"
	OutputRegex       RuleType = "output.regex"
	OutputJSON        RuleType = "output.json"
	ToolRequired      RuleType = "tool.required"
	ToolForbidden     RuleType = "tool.forbidden"
	ToolCount         RuleType = "tool.count"
	ToolArguments     RuleType = "tool.arguments"
	BudgetTools       RuleType = "budget.tools"
	BudgetModelCalls  RuleType = "budget.model_calls"
	BudgetTotalTokens RuleType = "budget.total_tokens"
)

// Rule describes one assertion. Expected is a JSON value, including quotes for strings.
type Rule struct {
	ID       string          `json:"id"`
	Type     RuleType        `json:"type"`
	Tool     string          `json:"tool,omitempty"`
	Path     *string         `json:"path,omitempty"`
	Expected json.RawMessage `json:"expected,omitempty"`
	Min      *int64          `json:"min,omitempty"`
	Max      *int64          `json:"max,omitempty"`
}

type compiledRule struct {
	id, tool string
	kind     RuleType
	min, max int64
	path     string
	tokens   []string
	expected any
	pattern  *regexp.Regexp
}

// RuleSet is immutable and safe to reuse across evaluations.
type RuleSet struct{ rules []compiledRule }

var ErrInvalidRules = errors.New("invalid evaluation rules")
