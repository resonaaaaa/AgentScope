package domain

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrRecordingDisabled       = errors.New("recording_disabled")
	ErrRecordingUnavailable    = errors.New("recording_unavailable")
	ErrRecordingCorrupt        = errors.New("recording_corrupt")
	ErrRecordingBudgetExceeded = errors.New("recording_budget_exceeded")
	ErrWindowInvalid           = errors.New("window_invalid")
	ErrPreviewDisabled         = errors.New("preview_disabled")
	ErrPreviewRejected         = errors.New("preview_rejected")
)

// ParseTraceID extracts and validates the 32-hex W3C trace-id from a traceparent header.
// Returns empty string if missing, malformed, or all-zero.
func ParseTraceID(traceparent string) string {
	parts := strings.Split(strings.TrimSpace(traceparent), "-")
	if len(parts) != 4 {
		return ""
	}
	ver, tid, pid, flags := parts[0], parts[1], parts[2], parts[3]
	if len(ver) != 2 || ver == "ff" || len(tid) != 32 || len(pid) != 16 || len(flags) != 2 {
		return ""
	}
	if !isLowerHex(ver) || !isLowerHex(tid) || !isLowerHex(pid) || !isLowerHex(flags) {
		return ""
	}
	if tid == "00000000000000000000000000000000" || pid == "0000000000000000" {
		return ""
	}
	return tid
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

type ExecutionLeaseSummary struct {
	RenewedAt time.Time `json:"renewed_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type ExecutionTaskSummary struct {
	TaskID               string     `json:"task_id"`
	AgentType            string     `json:"agent_type"`
	AgentVersion         string     `json:"agent_version"`
	SchemaVersion        string     `json:"schema_version"`
	Status               TaskStatus `json:"status"`
	Version              uint64     `json:"version"`
	AttemptCount         int32      `json:"attempt_count"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
	StartedAt            *time.Time `json:"started_at,omitempty"`
	FinishedAt           *time.Time `json:"finished_at,omitempty"`
	ErrorCode            string     `json:"error_code,omitempty"`
	SelectedCheckpointID string     `json:"selected_checkpoint_id,omitempty"`
	TraceID              string     `json:"trace_id,omitempty"`
}

type ExecutionAttemptSummary struct {
	AttemptID          string                 `json:"attempt_id"`
	AttemptNumber      int                    `json:"attempt_number"`
	Status             string                 `json:"status"`
	WorkerID           *string                `json:"worker_id,omitempty"`
	RunID              *string                `json:"run_id,omitempty"`
	CreatedAt          time.Time              `json:"created_at"`
	StartedAt          *time.Time             `json:"started_at,omitempty"`
	FinishedAt         *time.Time             `json:"finished_at,omitempty"`
	ErrorCode          *string                `json:"error_code,omitempty"`
	ResumeCheckpointID string                 `json:"resume_checkpoint_id,omitempty"`
	ResumedAt          *time.Time             `json:"resumed_at,omitempty"`
	TraceID            string                 `json:"trace_id,omitempty"`
	CurrentLease       *ExecutionLeaseSummary `json:"current_lease,omitempty"`
}

type ExecutionSummary struct {
	ObservedAt time.Time                 `json:"observed_at"`
	Task       ExecutionTaskSummary      `json:"task"`
	Attempts   []ExecutionAttemptSummary `json:"attempts"`
}

const (
	RecordingStateUnbound        = "unbound"
	RecordingStateDisabled       = "disabled"
	RecordingStateNotFound       = "not_found"
	RecordingStateUnavailable    = "unavailable"
	RecordingStateCorrupt        = "corrupt"
	RecordingStateBudgetExceeded = "budget_exceeded"
	RecordingStateInProgress     = "in_progress"
	RecordingStateIncomplete     = "incomplete"
	RecordingStateComplete       = "complete"
)

type RunProjectionMeta struct {
	RunID            string     `json:"run_id"`
	RecordingVersion int        `json:"recording_version"`
	StartedAt        time.Time  `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at,omitempty"`
	Status           string     `json:"status"`
	Complete         bool       `json:"complete"`
	MissingRunEnd    bool       `json:"missing_run_end"`
	LastSequence     string     `json:"last_sequence"`
}

type InspectSummaryDTO struct {
	ModelCalls       int `json:"model_calls"`
	ToolCalls        int `json:"tool_calls"`
	Pending          int `json:"pending"`
	Failures         int `json:"failures"`
	BusinessFailures int `json:"business_failures"`
}

type UsageCallDTO struct {
	StartSequence   string `json:"start_sequence"`
	FinalAtSequence string `json:"final_at_sequence,omitempty"`
	FrameAtSequence string `json:"frame_at_sequence,omitempty"`
	FinalTokens     int64  `json:"final_tokens"`
	ObservedTokens  int64  `json:"observed_tokens"`
	Conflict        bool   `json:"conflict"`
}

type UsageSummaryDTO struct {
	Status          string         `json:"status"`
	ConfirmedTokens int64          `json:"confirmed_tokens"`
	ObservedTokens  int64          `json:"observed_tokens"`
	MissingCalls    int            `json:"missing_calls"`
	Invalid         bool           `json:"invalid"`
	Calls           []UsageCallDTO `json:"calls"`
}

type AttemptRunSummary struct {
	ObservedAt      time.Time          `json:"observed_at"`
	AttemptID       string             `json:"attempt_id"`
	RunID           string             `json:"run_id,omitempty"`
	RecordingState  string             `json:"recording_state"`
	ThroughSequence string             `json:"through_sequence,omitempty"`
	Run             *RunProjectionMeta `json:"run,omitempty"`
	Inspect         *InspectSummaryDTO `json:"inspect,omitempty"`
	Usage           *UsageSummaryDTO   `json:"usage,omitempty"`
	DiagnosticCode  string             `json:"diagnostic_code,omitempty"`
}

type RunEventSummary struct {
	Sequence          string    `json:"sequence"`
	EventID           string    `json:"event_id"`
	Kind              string    `json:"kind"`
	At                time.Time `json:"at"`
	PayloadBytes      int       `json:"payload_bytes"`
	CallStartSequence string    `json:"call_start_sequence,omitempty"`
	CallKind          string    `json:"call_kind,omitempty"`
}

type RunEventsPage struct {
	RunID           string            `json:"run_id"`
	ThroughSequence string            `json:"through_sequence"`
	Events          []RunEventSummary `json:"events"`
	NextAfter       string            `json:"next_after,omitempty"`
}

type RunCallSummary struct {
	Kind                string     `json:"kind"`
	Status              string     `json:"status"`
	StartSequence       string     `json:"start_sequence"`
	EndSequence         string     `json:"end_sequence,omitempty"`
	StartedAt           time.Time  `json:"started_at"`
	FinishedAt          *time.Time `json:"finished_at,omitempty"`
	SourceStartSequence string     `json:"source_start_sequence,omitempty"`
	DeclarationIndex    *int       `json:"declaration_index,omitempty"`
	Declarations        int        `json:"declarations,omitempty"`
	Stream              bool       `json:"stream"`
	FrameCount          int        `json:"frame_count"`
	FrameSequences      []string   `json:"frame_sequences,omitempty"`
	ToolName            string     `json:"tool_name,omitempty"`
	ErrorKind           string     `json:"error_kind,omitempty"`
	ErrorCode           string     `json:"error_code,omitempty"`
	FailureStage        string     `json:"failure_stage,omitempty"`
	Prefix              string     `json:"prefix,omitempty"`
}

type RunCallsPage struct {
	RunID           string           `json:"run_id"`
	ThroughSequence string           `json:"through_sequence"`
	Calls           []RunCallSummary `json:"calls"`
	NextAfter       string           `json:"next_after,omitempty"`
}

type EffectSummary struct {
	EffectID           string    `json:"effect_id"`
	TaskID             string    `json:"task_id"`
	BusinessKeyPreview string    `json:"business_key_preview"`
	AttemptID          string    `json:"attempt_id"`
	CreatedAt          time.Time `json:"created_at"`
	Status             string    `json:"status"`
	OutputBytes        int64     `json:"output_bytes"`
}

type EffectAccessSummary struct {
	AccessSeq string    `json:"access_seq"`
	TaskID    string    `json:"task_id"`
	AttemptID string    `json:"attempt_id"`
	EffectID  *string   `json:"effect_id,omitempty"`
	Action    string    `json:"action"`
	Outcome   string    `json:"outcome"`
	CreatedAt time.Time `json:"created_at"`
}

type PreviewRequest struct {
	ResourceType string `json:"resource_type"`
	AttemptID    string `json:"attempt_id,omitempty"`
	Sequence     string `json:"sequence,omitempty"`
	CheckpointID string `json:"checkpoint_id,omitempty"`
	EffectID     string `json:"effect_id,omitempty"`
	Field        string `json:"field"`
}

type PreviewResponse struct {
	ResourceType  string `json:"resource_type"`
	Field         string `json:"field"`
	Content       string `json:"content"`
	Truncated     bool   `json:"truncated"`
	OriginalBytes int64  `json:"original_bytes"`
}
