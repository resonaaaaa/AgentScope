package recording

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

// ErrRunNotFound identifies an unknown run in a snapshot store.
var ErrRunNotFound = errors.New("run not found")

// Snapshot is one consistent, sequence-ordered read of a run and its events.
type Snapshot struct {
	Run    Run
	Events []ExecutionEvent
}

// RunSummary is the projection used for run listings.
type RunSummary struct {
	ID              string          `json:"id"`
	AgentType       string          `json:"agent_type"`
	AgentVersion    string          `json:"agent_version"`
	Status          RunStatus       `json:"status"`
	RecordingStatus RecordingStatus `json:"recording_status"`
	StartedAt       time.Time       `json:"started_at"`
	FinishedAt      *time.Time      `json:"finished_at,omitempty"`
}

// Validate checks structural integrity, including inspectable incomplete recordings.
func (s Snapshot) Validate() error {
	if err := s.validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidRecording, err)
	}
	return nil
}

func (s Snapshot) validate() error {
	run, events := s.Run, s.Events
	if !validName(run.ID) || !validName(run.AgentType) || !validName(run.AgentVersion) || run.StartedAt.IsZero() {
		return errors.New("invalid run metadata")
	}
	if run.Config != nil && !json.Valid(run.Config) {
		return errors.New("invalid run config")
	}
	if (run.Error != nil && run.Output != nil) || !validRecordedError(run.Error) || !validRecordedError(run.RecordingError) {
		return errors.New("invalid run result")
	}
	if len(events) == 0 || events[0].Kind != EventRunStarted || !events[0].At.Equal(run.StartedAt) {
		return errors.New("missing or inconsistent run start")
	}
	last := events[len(events)-1]
	switch run.Status {
	case RunRunning:
		if run.Output != nil || run.Error != nil {
			return errors.New("running run has a final result")
		}
		if run.FinishedAt != nil || last.Kind == EventRunFinished || (run.RecordingStatus != RecordingPending && run.RecordingStatus != RecordingFailed) {
			return errors.New("running run has inconsistent boundaries or recording status")
		}
	case RunSucceeded, RunFailed:
		if run.FinishedAt == nil || run.FinishedAt.Before(run.StartedAt) || last.Kind != EventRunFinished || !last.At.Equal(*run.FinishedAt) ||
			(run.RecordingStatus != RecordingComplete && run.RecordingStatus != RecordingFailed) {
			return errors.New("finished run has inconsistent boundaries or recording status")
		}
		wantError := run.Error
		if run.Output == nil && wantError == nil {
			wantError = run.RecordingError
		}
		if !sameOutput(run.Output, last.Output) || !reflect.DeepEqual(wantError, last.Error) {
			return errors.New("run and finish event results differ")
		}
	default:
		return errors.New("unknown run status")
	}

	seen := make(map[string]struct{})
	pending := make(map[string]pendingCall)
	for i, event := range events {
		if event.Sequence != uint64(i+1) || event.RunID != run.ID {
			return fmt.Errorf("inconsistent event at position %d", i+1)
		}
		if err := event.Validate(); err != nil {
			return fmt.Errorf("invalid event at sequence %d", event.Sequence)
		}
		switch event.Kind {
		case EventRunStarted:
			if i != 0 {
				return errors.New("repeated run start")
			}
		case EventRunFinished:
			if i != len(events)-1 {
				return errors.New("run finish is not the final event")
			}
		default:
			if event.Kind == EventModelCallStarted || event.Kind == EventToolCallStarted {
				if _, exists := seen[event.CallID]; exists {
					return fmt.Errorf("reused call ID at sequence %d", event.Sequence)
				}
				seen[event.CallID] = struct{}{}
			}
			if err := validateCallEvent(event, pending); err != nil {
				return fmt.Errorf("invalid call pair at sequence %d", event.Sequence)
			}
		}
	}
	if run.RecordingStatus == RecordingComplete && len(pending) > 0 {
		return errors.New("complete recording has unfinished calls")
	}
	return nil
}

func validRecordedError(err *RecordedError) bool {
	return err == nil || (err.Kind != "" && err.Message != "")
}

func sameOutput(a, b *agentscope.Message) bool {
	if a == nil || b == nil {
		return a == b
	}
	decode := func(m *agentscope.Message) (any, error) {
		data, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		var v any
		err = decoder.Decode(&v)
		return v, err
	}
	x, err := decode(a)
	y, otherErr := decode(b)
	return err == nil && otherErr == nil && reflect.DeepEqual(x, y)
}
