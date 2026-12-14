package evaluate

import (
	"encoding/json"

	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
)

type Reason string

const (
	AssertionFailed      Reason = "assertion_failed"
	InsufficientEvidence Reason = "insufficient_evidence"
)

type Location struct {
	Path            string `json:"path"`
	StepIndex       *int   `json:"step_index,omitempty"`
	StartedSequence uint64 `json:"started_sequence,omitempty"`
	CallID          string `json:"call_id,omitempty"`
	Gap             string `json:"gap,omitempty"`
}

type Issue struct {
	Reason   Reason   `json:"reason"`
	Location Location `json:"location"`
	Expected string   `json:"expected"`
	Actual   string   `json:"actual"`
	Message  string   `json:"message"`
}

// Observation preserves the known counts even when they cannot prove an upper bound.
type Observation struct {
	Min          *int64                     `json:"min,omitempty"`
	Max          *int64                     `json:"max,omitempty"`
	Observed     int64                      `json:"observed"`
	Tokens       *inspect.TokenUsageSummary `json:"tokens,omitempty"`
	MissingUsage []Location                 `json:"missing_usage,omitempty"`
}

type RuleResult struct {
	ID          string       `json:"id"`
	Type        RuleType     `json:"type"`
	Tool        string       `json:"tool,omitempty"`
	Observation *Observation `json:"observation,omitempty"`
	Issues      []Issue      `json:"issues"`
}

func (r RuleResult) Passed() bool { return len(r.Issues) == 0 }

type EvalResult struct {
	RunID           string                    `json:"run_id"`
	RecordingStatus recording.RecordingStatus `json:"recording_status"`
	Results         []RuleResult              `json:"results"`
}

func (r EvalResult) Passed() bool { return len(r.Results) > 0 && r.IssueCount() == 0 }

func (r EvalResult) IssueCount() int {
	count := 0
	for _, rule := range r.Results {
		count += len(rule.Issues)
	}
	return count
}

func (r EvalResult) PassedCount() int {
	count := 0
	for _, rule := range r.Results {
		if rule.Passed() {
			count++
		}
	}
	return count
}

// MarshalJSON derives the summary from the same results used by the text report.
func (r EvalResult) MarshalJSON() ([]byte, error) {
	type result EvalResult
	passed := r.PassedCount()
	return json.Marshal(struct {
		result
		Passed      bool `json:"passed"`
		RuleCount   int  `json:"rule_count"`
		PassedCount int  `json:"passed_count"`
		FailedCount int  `json:"failed_count"`
		IssueCount  int  `json:"issue_count"`
	}{result(r), r.Passed(), len(r.Results), passed, len(r.Results) - passed, r.IssueCount()})
}

func (r RuleResult) MarshalJSON() ([]byte, error) {
	type result RuleResult
	return json.Marshal(struct {
		result
		Passed bool `json:"passed"`
	}{result(r), r.Passed()})
}
