// Package evaluate checks built-in rules against a recorded trace.
package evaluate

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/recording"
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

func validName(s string) bool {
	return s != "" && utf8.ValidString(s) && strings.TrimSpace(s) == s
}

// Compile validates the entire set before making any rules available.
func Compile(rules []Rule) (RuleSet, error) {
	if len(rules) == 0 {
		return RuleSet{}, fmt.Errorf("%w: rules must be nonempty", ErrInvalidRules)
	}
	set := RuleSet{rules: make([]compiledRule, len(rules))}
	seen := make(map[string]bool)
	for i, r := range rules {
		if !validName(r.ID) || seen[r.ID] {
			return RuleSet{}, fmt.Errorf("%w: rules[%d].id must be valid and unique", ErrInvalidRules, i)
		}
		seen[r.ID] = true
		c, err := compileRule(r)
		if err != nil {
			return RuleSet{}, fmt.Errorf("%w: rules[%d].%w", ErrInvalidRules, i, err)
		}
		set.rules[i] = c
	}
	return set, nil
}

func compileRule(r Rule) (compiledRule, error) {
	c := compiledRule{id: r.ID, kind: r.Type, tool: r.Tool, min: -1, max: -1}
	tool := r.Type == ToolRequired || r.Type == ToolForbidden || r.Type == ToolCount || r.Type == ToolArguments
	jsonCheck := r.Type == ToolArguments || r.Type == OutputJSON
	budget := r.Type == BudgetModelCalls || r.Type == BudgetTotalTokens
	if tool && !validName(r.Tool) || !tool && r.Tool != "" {
		return c, errors.New("tool is missing, invalid or unexpected")
	}
	if jsonCheck != (r.Path != nil) {
		return c, errors.New("path is missing or unexpected")
	}
	if r.Min != nil {
		if r.Type != ToolCount || *r.Min < 0 {
			return c, errors.New("min is invalid or unexpected")
		}
		c.min = *r.Min
	}
	if r.Max != nil {
		if !budget && r.Type != ToolCount || *r.Max < 0 || *r.Max < c.min {
			return c, errors.New("max is invalid or below min")
		}
		c.max = *r.Max
	}
	switch r.Type {
	case ToolRequired, ToolForbidden, ToolCount, BudgetModelCalls, BudgetTotalTokens:
		if r.Expected != nil {
			return c, errors.New("expected is not supported for this rule")
		}
		if r.Max == nil && (budget || r.Type == ToolCount && r.Min == nil) {
			return c, errors.New("max or applicable min is required")
		}
		return c, nil
	case RunStatus, RunErrorKind, RunErrorCode, OutputContains, OutputRegex, OutputJSON, ToolArguments:
	default:
		return c, errors.New("type is unsupported")
	}
	v, ok := jsonvalue.Parse(r.Expected, false)
	if !ok || !utf8.Valid(r.Expected) {
		return c, errors.New("expected must be a JSON value with unique object keys")
	}
	if jsonCheck {
		c.path = *r.Path
		tokens, err := parsePointer(c.path)
		if err != nil {
			return c, err
		}
		c.tokens = tokens
		c.expected = jsonvalue.NormalizeNumbers(v)
		return c, nil
	}
	s, ok := v.(string)
	if !ok {
		return c, errors.New("expected must be a string")
	}
	c.expected = s
	switch r.Type {
	case RunStatus:
		if s != string(recording.RunSucceeded) && s != string(recording.RunFailed) {
			return c, errors.New("expected must be a final run status")
		}
	case RunErrorKind:
		switch agentscope.ErrorKind(s) {
		case agentscope.ErrorKindUnknown, agentscope.ErrorKindCanceled, agentscope.ErrorKindTimeout, agentscope.ErrorKindTransport,
			agentscope.ErrorKindProvider, agentscope.ErrorKindProtocol, agentscope.ErrorKindTool, agentscope.ErrorKindAgent, agentscope.ErrorKindRecording:
		default:
			return c, errors.New("expected must be a known error kind")
		}
	case RunErrorCode:
		if !validName(s) {
			return c, errors.New("expected must be a nonempty error code")
		}
	case OutputRegex:
		pattern, err := regexp.Compile(s)
		if err != nil {
			return c, errors.New("expected is an invalid regular expression")
		}
		c.pattern = pattern
	}
	return c, nil
}
