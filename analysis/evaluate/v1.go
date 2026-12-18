package evaluate

import (
	"github.com/resonaaaaa/AgentScope/analysis/inspect"
	legacy "github.com/resonaaaaa/AgentScope/evaluate"
)

// Keep v1 types and methods owned by their original package.
type RuleType = legacy.RuleType
type Rule = legacy.Rule
type RuleSet = legacy.RuleSet
type Reason = legacy.Reason
type Location = legacy.Location
type Issue = legacy.Issue
type Observation = legacy.Observation
type RuleResult = legacy.RuleResult
type EvalResult = legacy.EvalResult

const (
	SchemaVersion        = legacy.SchemaVersion
	RunStatus            = legacy.RunStatus
	RunErrorKind         = legacy.RunErrorKind
	RunErrorCode         = legacy.RunErrorCode
	OutputContains       = legacy.OutputContains
	OutputRegex          = legacy.OutputRegex
	OutputJSON           = legacy.OutputJSON
	ToolRequired         = legacy.ToolRequired
	ToolForbidden        = legacy.ToolForbidden
	ToolCount            = legacy.ToolCount
	ToolArguments        = legacy.ToolArguments
	BudgetModelCalls     = legacy.BudgetModelCalls
	BudgetTotalTokens    = legacy.BudgetTotalTokens
	AssertionFailed      = legacy.AssertionFailed
	InsufficientEvidence = legacy.InsufficientEvidence
)

var (
	ErrInvalidTrace = legacy.ErrInvalidTrace
	ErrInvalidRules = legacy.ErrInvalidRules
)

func Compile(rules []Rule) (RuleSet, error) { return legacy.Compile(rules) }

func ParseConfig(data []byte) (RuleSet, error) { return legacy.ParseConfig(data) }

func Evaluate(t inspect.Trace, rules RuleSet, credentials ...string) (EvalResult, error) {
	return legacy.Evaluate(t, rules, credentials...)
}
