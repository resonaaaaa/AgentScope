// Package diff compares two recorded traces without executing an agent.
package diff

import (
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type Classification string

const (
	Unchanged Classification = "unchanged"
	Modified  Classification = "modified"
	Added     Classification = "added"
	Removed   Classification = "removed"
)

// Input identifies a trace's origin. An empty Format means a raw stored trace.
type Input struct {
	Trace  inspect.Trace
	Format snapshotfile.Format
}

type Options struct {
	Credentials []string
}

type Source struct {
	RunID  string              `json:"run_id"`
	Format snapshotfile.Format `json:"format,omitempty"`
}

type StepLocation struct {
	Kind             inspect.StepKind   `json:"kind"`
	Status           inspect.StepStatus `json:"status"`
	CallID           string             `json:"call_id"`
	ToolName         string             `json:"tool_name,omitempty"`
	StartedSequence  uint64             `json:"started_sequence"`
	FinishedSequence *uint64            `json:"finished_sequence,omitempty"`
	StartedAt        time.Time          `json:"started_at"`
	FinishedAt       *time.Time         `json:"finished_at,omitempty"`
}

// FieldChange holds summaries, with no copy of the original values.
type FieldChange struct {
	Path      string `json:"path"`
	Baseline  string `json:"baseline"`
	Candidate string `json:"candidate"`
}

type StepDiff struct {
	Classification Classification `json:"classification"`
	Baseline       *StepLocation  `json:"baseline,omitempty"`
	Candidate      *StepLocation  `json:"candidate,omitempty"`
	Changes        []FieldChange  `json:"changes,omitempty"`
}

type IntegrityChange struct {
	Kind  string        `json:"kind"`
	Side  string        `json:"side,omitempty"`
	Field *FieldChange  `json:"field,omitempty"`
	Step  *StepLocation `json:"step,omitempty"`
}

type RunMetrics struct {
	Duration *time.Duration            `json:"duration_ns"`
	Tokens   inspect.TokenUsageSummary `json:"tokens"`
}

type StepObservations struct {
	Duration *time.Duration    `json:"duration_ns"`
	Usage    *agentscope.Usage `json:"usage"`
}

type StepMetrics struct {
	Baseline              *StepLocation    `json:"baseline"`
	Candidate             *StepLocation    `json:"candidate"`
	BaselineObservations  StepObservations `json:"baseline_observations"`
	CandidateObservations StepObservations `json:"candidate_observations"`
}

type Metrics struct {
	Baseline  RunMetrics    `json:"baseline"`
	Candidate RunMetrics    `json:"candidate"`
	Steps     []StepMetrics `json:"steps"`
}

type DiffReport struct {
	Baseline                  Source            `json:"baseline"`
	Candidate                 Source            `json:"candidate"`
	ConditionChanges          []FieldChange     `json:"condition_changes"`
	StepDiffs                 []StepDiff        `json:"step_diffs"`
	RunResultChanges          []FieldChange     `json:"run_result_changes"`
	RecordingIntegrityChanges []IntegrityChange `json:"recording_integrity_changes"`
	Metrics                   Metrics           `json:"metrics"`
}

type Divergence struct {
	StepIndex *int `json:"step_index,omitempty"`
	RunResult bool `json:"run_result,omitempty"`
}

// FirstDivergence locates the first confirmed semantic execution change.
func (r DiffReport) FirstDivergence() *Divergence {
	for i, step := range r.StepDiffs {
		if step.Classification != Unchanged {
			return &Divergence{StepIndex: &i}
		}
	}
	if len(r.RunResultChanges) != 0 {
		return &Divergence{RunResult: true}
	}
	return nil
}

// ChangeCount counts changed steps and condition, result, and integrity entries.
func (r DiffReport) ChangeCount() int {
	total := len(r.ConditionChanges) + len(r.RunResultChanges) + len(r.RecordingIntegrityChanges)
	for _, step := range r.StepDiffs {
		if step.Classification != Unchanged {
			total++
		}
	}
	return total
}
