// Package inspect builds step timelines and protected reports.
package inspect

import (
	"encoding/json"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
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
	if err := snapshot.Validate(); err != nil {
		return Trace{}, err
	}
	trace := Trace{Run: snapshot.Run.Clone(), Steps: make([]Step, 0)}
	pending := make(map[string]int)
	for _, event := range snapshot.Events {
		switch event.Kind {
		case recording.EventModelCallStarted, recording.EventToolCallStarted:
			event := event.Clone()
			kind := ModelStep
			if event.Kind == recording.EventToolCallStarted {
				kind = ToolStep
			}
			pending[event.CallID] = len(trace.Steps)
			trace.Steps = append(trace.Steps, Step{Kind: kind, CallID: event.CallID, StartedSequence: event.Sequence, StartedAt: event.At,
				ModelInput: event.ModelInput, ToolName: event.ToolName, ToolInput: event.ToolInput})
		case recording.EventModelCallFinished, recording.EventToolCallFinished:
			event := event.Clone()
			step := &trace.Steps[pending[event.CallID]]
			step.FinishedSequence, step.FinishedAt = &event.Sequence, &event.At
			step.ModelOutput, step.ToolOutput, step.Error = event.ModelOutput, event.ToolOutput, event.Error
			delete(pending, event.CallID)
		}
	}
	return trace, nil
}
