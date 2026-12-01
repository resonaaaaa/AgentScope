package recording

import (
	"context"
	"errors"
	"fmt"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

// ErrInvalidRecording indicates persisted recording data failed integrity validation.
var ErrInvalidRecording = errors.New("invalid recording")

// RecordedError is the portable, diagnostic form of an error.
type RecordedError struct {
	Kind    agentscope.ErrorKind `json:"kind"`
	Code    string               `json:"code,omitempty"`
	Message string               `json:"message"`
}

// RecordError classifies an error without storing arbitrary, possibly sensitive text.
func RecordError(err error) *RecordedError {
	if err == nil {
		return nil
	}
	var writeErr *WriteError
	if errors.As(err, &writeErr) {
		return &RecordedError{Kind: agentscope.ErrorKindRecording, Code: writeErr.ErrorCode(), Message: "recording error"}
	}
	if errors.Is(err, context.Canceled) {
		return &RecordedError{Kind: agentscope.ErrorKindCanceled, Code: "context.canceled", Message: "operation canceled"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &RecordedError{Kind: agentscope.ErrorKindTimeout, Code: "context.deadline_exceeded", Message: "deadline exceeded"}
	}
	var semantic agentscope.SemanticError
	if errors.As(err, &semantic) {
		kind := semantic.ErrorKind()
		if kind == "" {
			kind = agentscope.ErrorKindUnknown
		}
		return &RecordedError{Kind: kind, Code: semantic.ErrorCode(), Message: string(kind) + " error"}
	}
	return &RecordedError{Kind: agentscope.ErrorKindUnknown, Message: "unknown error"}
}

// WriteError marks a failure to persist a recording boundary.
type WriteError struct {
	Stage string
	Cause error
}

func (e *WriteError) Error() string {
	if e == nil {
		return "recording write failed"
	}
	return fmt.Sprintf("recording %s write failed: %v", e.Stage, e.Cause)
}

func (e *WriteError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func (e *WriteError) ErrorKind() agentscope.ErrorKind { return agentscope.ErrorKindRecording }
func (e *WriteError) ErrorCode() string               { return "recording." + e.Stage }
