package replay

import (
	"context"
	"fmt"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

// ReplayErrorKind identifies an infrastructure or contract failure during replay.
type ReplayErrorKind string

const (
	ErrKindInvalidRecording ReplayErrorKind = "invalid_recording"
	ErrKindInputMismatch    ReplayErrorKind = "input_mismatch"
	ErrKindConfigMismatch   ReplayErrorKind = "config_mismatch"
	ErrKindRequestMismatch  ReplayErrorKind = "request_mismatch"
	ErrKindUnexpectedCall   ReplayErrorKind = "unexpected_call"
	ErrKindUnconsumedEvents ReplayErrorKind = "unconsumed_events"
	ErrKindResultMismatch   ReplayErrorKind = "result_mismatch"
	ErrKindTripwire         ReplayErrorKind = "tripwire_triggered"
)

// ReplayError identifies the first failure, with its run and event position.
type ReplayError struct {
	Kind     ReplayErrorKind
	RunID    string
	Sequence uint64
	Message  string
	Mismatch *Mismatch
	Cause    error
}

func (e *ReplayError) Error() string {
	message := "replay " + string(e.Kind)
	if e.Sequence != 0 {
		message += fmt.Sprintf(" at sequence %d", e.Sequence)
	}
	if e.Message != "" {
		message += ": " + e.Message
	}
	if e.RunID != "" {
		message += fmt.Sprintf(" (run %s)", e.RunID)
	}
	if m := e.Mismatch; m != nil {
		message += fmt.Sprintf(" (%s: expected %s, got %s)", m.Field, m.Expected, m.Actual)
	}
	return message
}

func (e *ReplayError) Unwrap() error { return e.Cause }

func requestMismatch(diff *Mismatch) *ReplayError {
	return &ReplayError{Kind: ErrKindRequestMismatch, RunID: diff.RunID, Sequence: diff.Sequence, Mismatch: diff}
}

// RecordedCallError restores the stable semantics of a historical call error.
type RecordedCallError struct {
	Recorded recording.RecordedError
}

var _ agentscope.SemanticError = (*RecordedCallError)(nil)

func NewRecordedCallError(rec recording.RecordedError) *RecordedCallError {
	return &RecordedCallError{Recorded: rec}
}

func (e *RecordedCallError) Error() string {
	if e.Recorded.Message != "" {
		return e.Recorded.Message
	}
	return "recorded call failed"
}

func (e *RecordedCallError) ErrorKind() agentscope.ErrorKind { return e.Recorded.Kind }
func (e *RecordedCallError) ErrorCode() string               { return e.Recorded.Code }

func (e *RecordedCallError) Is(target error) bool {
	return (target == context.Canceled && e.Recorded.Kind == agentscope.ErrorKindCanceled) ||
		(target == context.DeadlineExceeded && e.Recorded.Kind == agentscope.ErrorKindTimeout)
}
