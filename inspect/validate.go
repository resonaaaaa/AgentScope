package inspect

import (
	"errors"
	"fmt"

	"github.com/resonaaaaa/AgentScope/recording"
)

// Validate reconstructs event positions and checks the recorded lifecycle.
func (t Trace) Validate() error {
	last := 1 + len(t.Steps)
	// Count the number of finished steps and the run finish event.
	for _, step := range t.Steps {
		if step.FinishedSequence != nil {
			last++
		}
	}
	if t.Run.FinishedAt != nil {
		last++
	}
	if t.Run.LastSequence != 0 && t.Run.LastSequence != uint64(last) {
		return errors.New("last sequence does not match trace positions")
	}
	events := make([]recording.ExecutionEvent, last)
	// set returns true if the event was successfully set, false if the position is invalid or already set.
	set := func(e recording.ExecutionEvent) bool {
		if e.Sequence == 0 || e.Sequence > uint64(last) || events[e.Sequence-1].Kind != "" {
			return false
		}
		e.RunID = t.Run.ID
		events[e.Sequence-1] = e
		return true
	}
	set(recording.ExecutionEvent{Sequence: 1, Kind: recording.EventRunStarted, At: t.Run.StartedAt})
	if t.Run.FinishedAt != nil {
		result := t.Run.Error
		if result == nil && t.Run.Output == nil {
			result = t.Run.RecordingError
		}
		set(recording.ExecutionEvent{Sequence: uint64(last), Kind: recording.EventRunFinished, At: *t.Run.FinishedAt, Output: t.Run.Output, Error: result})
	}
	var previous uint64
	for i, s := range t.Steps {
		start, finish := recording.EventModelCallStarted, recording.EventModelCallFinished
		switch s.Kind {
		case ModelStep:
		case ToolStep:
			start, finish = recording.EventToolCallStarted, recording.EventToolCallFinished
		default:
			return fmt.Errorf("step %d: invalid kind", i)
		}
		if s.StartedSequence <= previous || !set(recording.ExecutionEvent{
			Sequence: s.StartedSequence, Kind: start, CallID: s.CallID, At: s.StartedAt,
			ToolName: s.ToolName, ToolInput: s.ToolInput, ModelInput: s.ModelInput,
		}) {
			return fmt.Errorf("step %d: invalid start position", i)
		}
		previous = s.StartedSequence
		if s.FinishedSequence == nil {
			if s.FinishedAt != nil || s.ModelOutput != nil || s.ToolOutput != nil || s.Error != nil {
				return fmt.Errorf("step %d: pending step has a result", i)
			}
			continue
		}
		if s.FinishedAt == nil || *s.FinishedSequence <= s.StartedSequence || !set(recording.ExecutionEvent{
			Sequence: *s.FinishedSequence, Kind: finish, CallID: s.CallID, At: *s.FinishedAt,
			ToolName: s.ToolName, ToolOutput: s.ToolOutput, ModelOutput: s.ModelOutput, Error: s.Error,
		}) {
			return fmt.Errorf("step %d: invalid finish position", i)
		}
	}
	return (recording.Snapshot{Run: t.Run, Events: events}).Validate()
}
