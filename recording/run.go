package recording

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

type RunStatus string

const (
	RunRunning   RunStatus = "running"
	RunSucceeded RunStatus = "succeeded"
	RunFailed    RunStatus = "failed"
)

type RecordingStatus string

const (
	RecordingPending  RecordingStatus = "pending"
	RecordingComplete RecordingStatus = "complete"
	RecordingFailed   RecordingStatus = "failed"
)

// Run tracks Agent execution and recording completeness independently.
type Run struct {
	ID              string              `json:"id"`
	AgentType       string              `json:"agent_type"`
	AgentVersion    string              `json:"agent_version"`
	Input           string              `json:"input"`
	Config          json.RawMessage     `json:"config"`
	Status          RunStatus           `json:"status"`
	RecordingStatus RecordingStatus     `json:"recording_status"`
	Output          *agentscope.Message `json:"output,omitempty"`
	Error           *RecordedError      `json:"error,omitempty"`
	RecordingError  *RecordedError      `json:"recording_error,omitempty"`
	StartedAt       time.Time           `json:"started_at"`
	FinishedAt      *time.Time          `json:"finished_at,omitempty"`
	LastSequence    uint64              `json:"last_sequence"` // The sequence number of the last recorded event, used for ordering and validation.
}

// Clone returns an independent copy of the run and its payloads.
func (r Run) Clone() Run {
	r.Config = slices.Clone(r.Config)
	r.Output = cloneMessagePointer(r.Output)
	r.Error = clonePointer(r.Error)
	r.RecordingError = clonePointer(r.RecordingError)
	r.FinishedAt = clonePointer(r.FinishedAt)
	return r
}

// FinalizeRun prepares the final Run and event for a Recorder to commit together.
func FinalizeRun(run Run, sequence uint64, at time.Time, pendingCalls bool, output *agentscope.Message, runErr error) (Run, ExecutionEvent, error) {
	next := run
	next.FinishedAt = &at
	next.LastSequence = sequence

	if runErr != nil {
		next.Status = RunFailed
	} else {
		next.Status = RunSucceeded
	}

	next.Error = RecordError(originalRunError(runErr))

	var writeErr *WriteError
	if errors.As(runErr, &writeErr) || next.RecordingStatus == RecordingFailed || pendingCalls {
		next.RecordingStatus = RecordingFailed
		if next.RecordingError == nil {
			if writeErr != nil {
				next.RecordingError = RecordError(writeErr)
			} else {
				next.RecordingError = RecordError(&WriteError{Stage: "incomplete", Cause: errors.New("incomplete call events")})
			}
		}
	} else {
		next.RecordingStatus = RecordingComplete
	}
	if output != nil {
		copy, err := cloneMessage(*output)
		if err != nil {
			return Run{}, ExecutionEvent{}, err
		}
		next.Output = &copy
	}
	eventError := next.Error
	if eventError == nil && next.Output == nil {
		eventError = next.RecordingError
	}
	event := ExecutionEvent{
		RunID: run.ID, Sequence: sequence,
		Kind: EventRunFinished, At: at, Output: next.Output, Error: eventError,
	}
	if err := event.Validate(); err != nil {
		return Run{}, ExecutionEvent{}, err
	}
	return next, event, nil
}

// originalRunError removes recording write failures while preserving execution error chains.
func originalRunError(err error) error {
	var writeErr *WriteError
	if !errors.As(err, &writeErr) {
		return err
	}
	if _, ok := err.(*WriteError); ok {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		originals := make([]error, 0, len(children))
		for _, child := range children {
			if original := originalRunError(child); original != nil {
				originals = append(originals, original)
			}
		}
		return errors.Join(originals...)
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return originalRunError(wrapped.Unwrap())
	}
	return err
}
