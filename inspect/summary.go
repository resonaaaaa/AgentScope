package inspect

import "time"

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
