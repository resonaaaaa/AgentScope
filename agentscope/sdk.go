package agentscope

import (
	"encoding/json"
	"errors"
	"fmt"
)

type Mode string

const (
	ModeLive   Mode = "live"
	ModeRecord Mode = "record"
	ModeReplay Mode = "replay"
)

type ScopeConfig struct {
	Mode           Mode
	Recorder       Recorder
	SnapshotReader SnapshotReader
	ToolRegistry   *ToolRegistry
}

type RunOptions struct {
	ReplaySourceRunID string
	Metadata          map[string]json.RawMessage
}

type RunStatus string

const (
	RunStatusSucceeded RunStatus = "succeeded"
	RunStatusFailed    RunStatus = "failed"
	RunStatusCancelled RunStatus = "cancelled"
)

type RunOutcome struct {
	Status RunStatus
	Error  *RunError
}

type RunError struct {
	Code    string
	Message string
}

var (
	ErrInvalidConfig      = errors.New("invalid config")
	ErrScopeClosed        = errors.New("scope is closed")
	ErrScopeHasActiveRuns = errors.New("scope has active runs")
)

var (
	ErrRunNotOpen             = errors.New("run is not open")
	ErrRunHasActiveOperations = errors.New("run has active operations")
)

var (
	ErrInvalidModelCallRef  = errors.New("invalid model call reference")
	ErrModelCallNotComplete = errors.New("model call is not complete")
	ErrModelStreamClosed    = errors.New("model stream is closed")
	ErrConcurrentStreamRecv = errors.New("concurrent stream receive")
	ErrModelProtocol        = errors.New("model protocol violation")
)

var (
	ErrInvalidToolCall           = errors.New("invalid tool call")
	ErrToolCallMismatch          = errors.New("tool call mismatch")
	ErrToolInvocationAlreadyUsed = errors.New("tool invocation already used")

	ErrToolAlreadyRegistered = errors.New("tool already registered")
	ErrToolRegistryFrozen    = errors.New("tool registry is frozen")
	ErrInvalidToolDefinition = errors.New("invalid tool definition")
	ErrInvalidToolResult     = errors.New("invalid tool result")
)

var (
	ErrRecording          = errors.New("recording failed")
	ErrRecordingIntegrity = errors.New("recording integrity error")

	ErrReplayMismatch             = errors.New("replay mismatch")
	ErrReplayAmbiguous            = errors.New("ambiguous replay identity")
	ErrModelInvocationAlreadyUsed = errors.New("model invocation already used")
	ErrReplayIntegrity            = errors.New("replay integrity error")
	ErrReplayAlreadyConsumed      = errors.New("replay record already consumed")
)

type SDKError struct {
	Kind      error
	Operation string
	Stage     FailureStage
	RunID     string
	CallID    string
	Cause     error
}
type FailureStage string

const (
	FailureStageValidation       FailureStage = "validation"
	FailureStageStartedRecording FailureStage = "started_recording"

	FailureStageModelExecution   FailureStage = "model_execution"
	FailureStageModelStreamRecv  FailureStage = "model_stream_recv"
	FailureStageChunkRecording   FailureStage = "chunk_recording"
	FailureStageResponseAssembly FailureStage = "response_assembly"

	FailureStageToolExecution FailureStage = "tool_execution"

	FailureStageFinishedRecording FailureStage = "finished_recording"
	FailureStageRunFinish         FailureStage = "run_finish"

	FailureStageReplayLookup FailureStage = "replay_lookup"
)

func (e *SDKError) Error() string {
	message := fmt.Sprintf("%s (%s, run=%s, call=%s): %v", e.Operation, e.Stage, e.RunID, e.CallID, e.Kind)
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", message, e.Cause)
	}
	return message
}

func (e *SDKError) Is(target error) bool { return target == e.Kind }
func (e *SDKError) Unwrap() error        { return e.Cause }

func validationError(op, runID string, kind, cause error) error {
	return &SDKError{Kind: kind, Operation: op, Stage: FailureStageValidation, RunID: runID, Cause: cause}
}
