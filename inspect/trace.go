// Package inspect builds step timelines and protected reports.
package inspect

import (
	"encoding/json"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/trace"
)

type StepKind string

const (
	ModelStep StepKind = "model"
	ToolStep  StepKind = "tool"
)

type StepStatus string

const (
	StepPending   StepStatus = "pending"
	StepSucceeded StepStatus = "succeeded"
	StepFailed    StepStatus = "failed"
)

type Trace struct {
	Run   recording.Run
	Steps []Step
}

type Step struct {
	Kind             StepKind                  `json:"kind"`
	CallID           string                    `json:"call_id"`
	StartedSequence  uint64                    `json:"started_sequence"`
	FinishedSequence *uint64                   `json:"finished_sequence,omitempty"`
	StartedAt        time.Time                 `json:"started_at"`
	FinishedAt       *time.Time                `json:"finished_at,omitempty"`
	ModelInput       *agentscope.ModelRequest  `json:"model_input,omitempty"`
	ModelOutput      *agentscope.ModelResponse `json:"model_output,omitempty"`
	ToolName         string                    `json:"tool_name,omitempty"`
	ToolInput        json.RawMessage           `json:"tool_input,omitempty"`
	ToolOutput       json.RawMessage           `json:"tool_output,omitempty"`
	Error            *recording.RecordedError  `json:"error,omitempty"`
}

func (s Step) Status() StepStatus {
	if s.FinishedSequence == nil {
		return StepPending
	}
	if s.Error != nil {
		return StepFailed
	}
	return StepSucceeded
}

func duration(start time.Time, finish *time.Time) *time.Duration {
	if finish == nil || finish.Before(start) {
		return nil
	}
	d := finish.Sub(start)
	return &d
}

func (s Step) Duration() *time.Duration { return duration(s.StartedAt, s.FinishedAt) }

// Build groups events by CallID in start order, with payloads independent of the snapshot.
func Build(snapshot recording.Snapshot) (Trace, error) {
	projection, err := trace.FromSnapshot(snapshot)
	if err != nil {
		return Trace{}, err
	}
	result := Trace{Run: *projection.Legacy, Steps: make([]Step, 0, len(projection.Steps))}
	for _, s := range projection.Steps {
		v := Step{Kind: StepKind(s.Kind), CallID: s.CallID, StartedSequence: s.Start.Sequence, StartedAt: s.Start.At, ModelInput: s.Request, ModelOutput: s.Response, ToolName: s.Name, ToolInput: s.Arguments, ToolOutput: s.Output, Error: s.LegacyError}
		if s.End != nil {
			v.FinishedAt = &s.End.At
			v.FinishedSequence = &s.End.Sequence
		}
		result.Steps = append(result.Steps, v)
	}
	return result, nil
}
