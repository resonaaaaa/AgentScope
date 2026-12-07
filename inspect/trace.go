// Package inspect builds step timelines and protected reports.
package inspect

import (
	"encoding/json"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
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

type TokenUsageStatus string

const (
	TokenUsageComplete    TokenUsageStatus = "complete"
	TokenUsagePartial     TokenUsageStatus = "partial"
	TokenUsageUnavailable TokenUsageStatus = "unavailable"
)

type TokenUsageSummary struct {
	PromptTokens     int64            `json:"prompt_tokens"`
	CompletionTokens int64            `json:"completion_tokens"`
	TotalTokens      int64            `json:"total_tokens"`
	ReportedCalls    int              `json:"reported_calls"`
	MissingCalls     int              `json:"missing_calls"`
	Status           TokenUsageStatus `json:"status"`
}

type TraceSummary struct {
	ModelCalls     int               `json:"model_calls"`
	ToolCalls      int               `json:"tool_calls"`
	CompletedSteps int               `json:"completed_steps"`
	PendingSteps   int               `json:"pending_steps"`
	FailedSteps    int               `json:"failed_steps"`
	Duration       *time.Duration    `json:"duration_ns,omitempty"`
	Tokens         TokenUsageSummary `json:"tokens"`
}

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

func (t Trace) Summary() TraceSummary {
	summary := TraceSummary{Duration: duration(t.Run.StartedAt, t.Run.FinishedAt)}
	for _, step := range t.Steps {
		status := step.Status()
		if status == StepPending {
			summary.PendingSteps++
		} else {
			summary.CompletedSteps++
		}
		if status == StepFailed {
			summary.FailedSteps++
		}
		if step.Kind == ToolStep {
			summary.ToolCalls++
			continue
		}
		summary.ModelCalls++
		if status != StepSucceeded || step.ModelOutput == nil || step.ModelOutput.Usage == nil {
			summary.Tokens.MissingCalls++
			continue
		}
		usage := step.ModelOutput.Usage
		summary.Tokens.ReportedCalls++
		summary.Tokens.PromptTokens += int64(usage.PromptTokens)
		summary.Tokens.CompletionTokens += int64(usage.CompletionTokens)
		summary.Tokens.TotalTokens += int64(usage.TotalTokens)
	}
	switch {
	case summary.Tokens.ReportedCalls == 0:
		summary.Tokens.Status = TokenUsageUnavailable
	case summary.Tokens.MissingCalls == 0:
		summary.Tokens.Status = TokenUsageComplete
	default:
		summary.Tokens.Status = TokenUsagePartial
	}
	return summary
}

type StepReport struct {
	Step
	Status   StepStatus     `json:"status"`
	Duration *time.Duration `json:"duration_ns,omitempty"`
}

type Report struct {
	Run              recording.Run                    `json:"run"`
	Steps            []StepReport                     `json:"steps"`
	Summary          TraceSummary                     `json:"summary"`
	SourceFormat     snapshotfile.Format              `json:"source_format,omitempty"`
	SourceDiagnostic *snapshotfile.DiagnosticMetadata `json:"source_diagnostic,omitempty"`
	Presentation     *snapshotfile.DiagnosticMetadata `json:"presentation"`
}

// NewReport aggregates a protected copy and retains diagnostic provenance.
func NewReport(source snapshotfile.LoadedSnapshot, options snapshotfile.DiagnosticOptions) (Report, error) {
	protected, err := snapshotfile.Redact(source.Snapshot, options)
	if err != nil {
		return Report{}, err
	}
	trace, err := Build(protected.Snapshot)
	if err != nil {
		return Report{}, err
	}
	report := Report{Run: trace.Run, Steps: make([]StepReport, 0, len(trace.Steps)), Summary: trace.Summary(),
		SourceFormat: source.Format, SourceDiagnostic: source.Diagnostic, Presentation: protected.Diagnostic}
	for _, step := range trace.Steps {
		report.Steps = append(report.Steps, StepReport{Step: step, Status: step.Status(), Duration: step.Duration()})
	}
	return report, nil
}
