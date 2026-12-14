package regression

import (
	"encoding/json"

	"github.com/resonaaaaa/AgentScope/diff"
	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/replay"
)

type Status string

const (
	Passed Status = "passed"
	Failed Status = "failed"
	Error  Status = "error"
)

type CaseError struct {
	Stage   string `json:"stage"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// ReplayReport records strict replay and its first deviation, when present.
type ReplayReport struct {
	Passed   bool                   `json:"passed"`
	Kind     replay.ReplayErrorKind `json:"kind,omitempty"`
	RunID    string                 `json:"run_id,omitempty"`
	Sequence uint64                 `json:"sequence,omitempty"`
	Field    string                 `json:"field,omitempty"`
	Expected string                 `json:"expected,omitempty"`
	Actual   string                 `json:"actual,omitempty"`
}

type Comparison struct {
	diff.DiffReport
	ChangeCount     int              `json:"change_count"`
	FirstDivergence *diff.Divergence `json:"first_divergence"`
}

type CaseResult struct {
	ID         string               `json:"id"`
	Status     Status               `json:"status"`
	Evidence   string               `json:"evidence,omitempty"`
	Evaluation *evaluate.EvalResult `json:"evaluation,omitempty"`
	Diff       *Comparison          `json:"diff,omitempty"`
	Replay     *ReplayReport        `json:"replay,omitempty"`
	Error      *CaseError           `json:"error,omitempty"`
}

func (r CaseResult) Passed() bool { return r.Status == Passed }

type Counts struct {
	Total  int `json:"total"`
	Passed int `json:"passed"`
	Failed int `json:"failed"`
	Errors int `json:"errors"`
}

type SuiteResult struct {
	Cases []CaseResult `json:"cases"`
}

func (r SuiteResult) Counts() Counts {
	counts := Counts{Total: len(r.Cases)}
	for _, c := range r.Cases {
		switch c.Status {
		case Passed:
			counts.Passed++
		case Failed:
			counts.Failed++
		default:
			counts.Errors++
		}
	}
	return counts
}

func (r SuiteResult) Passed() bool {
	counts := r.Counts()
	return counts.Total > 0 && counts.Passed == counts.Total
}

func (r SuiteResult) MarshalJSON() ([]byte, error) {
	counts := r.Counts()
	return json.Marshal(struct {
		Cases  []CaseResult `json:"cases"`
		Counts Counts       `json:"counts"`
		Passed bool         `json:"passed"`
	}{r.Cases, counts, counts.Total > 0 && counts.Passed == counts.Total})
}
