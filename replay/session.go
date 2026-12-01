package replay

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

// SnapshotReader loads run metadata and its ordered events.
type SnapshotReader interface {
	Snapshot(ctx context.Context, runID string) (recording.Run, []recording.ExecutionEvent, error)
}

// Session owns a snapshot and its cursor for one sequential replay.
type Session struct {
	run    recording.Run
	events []recording.ExecutionEvent
	cursor int
}

// OpenSession loads and validates the snapshot for runID.
func OpenSession(ctx context.Context, reader SnapshotReader, runID string) (*Session, error) {
	if ctx == nil || reader == nil || !validRunID(runID) {
		return nil, &ReplayError{Kind: ErrKindInvalidRecording, RunID: runID, Message: "snapshot requires a context, reader, and valid run ID"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	run, events, err := reader.Snapshot(ctx, runID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		if errors.Is(err, recording.ErrInvalidRecording) {
			return nil, &ReplayError{Kind: ErrKindInvalidRecording, RunID: runID, Message: "invalid snapshot", Cause: err}
		}
		return nil, fmt.Errorf("read snapshot %q: %w", runID, err)
	}
	if run.ID != runID {
		return nil, &ReplayError{Kind: ErrKindInvalidRecording, RunID: runID, Message: "snapshot returned a different run"}
	}
	return NewSession(run, events)
}

// NewSession validates and copies a complete recording.
func NewSession(run recording.Run, events []recording.ExecutionEvent) (*Session, error) {
	if !validRunID(run.ID) || run.RecordingStatus != recording.RecordingComplete || run.RecordingError != nil {
		return nil, invalidRecording(run.ID, 0, "run does not have a complete recording")
	}
	if run.LastSequence != uint64(len(events)) {
		return nil, invalidRecording(run.ID, 0, fmt.Sprintf("run last sequence is %d but snapshot contains %d events", run.LastSequence, len(events)))
	}
	if len(events) < 2 || run.FinishedAt == nil {
		return nil, invalidRecording(run.ID, 0, "recording is missing run boundaries")
	}
	first, last := events[0], events[len(events)-1]
	if first.Kind != recording.EventRunStarted || !first.At.Equal(run.StartedAt) {
		return nil, invalidRecording(run.ID, 1, "run start does not match the recording")
	}
	if last.Kind != recording.EventRunFinished || !last.At.Equal(*run.FinishedAt) || !matchesRunOutcome(run, last) {
		return nil, invalidRecording(run.ID, uint64(len(events)), "run finish does not match the recording")
	}
	for i, event := range events {
		sequence := uint64(i + 1)
		if event.RunID != run.ID || event.Sequence != sequence {
			return nil, invalidRecording(run.ID, sequence, "event run ID or sequence is inconsistent")
		}
		if err := event.Validate(); err != nil {
			return nil, &ReplayError{Kind: ErrKindInvalidRecording, RunID: run.ID, Sequence: sequence, Message: "invalid event payload", Cause: err}
		}
	}
	seen := make(map[string]struct{})
	for i := 1; i < len(events)-1; i += 2 {
		started, finished := events[i], events[i+1]
		if !matchesCall(started, finished) {
			return nil, invalidRecording(run.ID, started.Sequence, "call must have adjacent matching start and finish events")
		}
		if _, exists := seen[started.CallID]; exists {
			return nil, invalidRecording(run.ID, started.Sequence, "call ID is reused")
		}
		seen[started.CallID] = struct{}{}
	}
	s := &Session{run: cloneRun(run), events: make([]recording.ExecutionEvent, len(events))}
	for i, event := range events {
		s.events[i] = cloneEvent(event)
	}
	return s, nil
}

func validRunID(id string) bool { return id != "" && strings.TrimSpace(id) == id }

func invalidRecording(runID string, sequence uint64, message string) *ReplayError {
	return &ReplayError{Kind: ErrKindInvalidRecording, RunID: runID, Sequence: sequence, Message: message}
}

func matchesRunOutcome(run recording.Run, finished recording.ExecutionEvent) bool {
	switch run.Status {
	case recording.RunSucceeded:
		return run.Error == nil && finished.Error == nil && run.Output != nil && finished.Output != nil &&
			matchMessage("output", *run.Output, *finished.Output) == nil
	case recording.RunFailed:
		return run.Output == nil && finished.Output == nil && run.Error != nil && finished.Error != nil && *run.Error == *finished.Error
	default:
		return false
	}
}

func matchesCall(started, finished recording.ExecutionEvent) bool {
	if started.CallID == "" || started.CallID != finished.CallID {
		return false
	}
	return (started.Kind == recording.EventModelCallStarted && finished.Kind == recording.EventModelCallFinished) ||
		(started.Kind == recording.EventToolCallStarted && finished.Kind == recording.EventToolCallFinished && started.ToolName == finished.ToolName)
}

// Run returns an independent copy of the recorded run.
func (s *Session) Run() recording.Run { return cloneRun(s.run) }

// NextEvent returns a copy of the next event without advancing the cursor.
func (s *Session) NextEvent() (recording.ExecutionEvent, error) {
	event, err := s.nextEvent()
	return cloneEvent(event), err
}

func (s *Session) nextEvent() (recording.ExecutionEvent, error) {
	if s == nil {
		return recording.ExecutionEvent{}, invalidRecording("", 0, "session is nil")
	}
	if s.cursor >= len(s.events) {
		return recording.ExecutionEvent{}, &ReplayError{Kind: ErrKindUnexpectedCall, RunID: s.run.ID, Message: "recording is exhausted"}
	}
	return s.events[s.cursor], nil
}

// NextCallFinished copies the current call's finish event without consuming it.
func (s *Session) NextCallFinished(callID string) (recording.ExecutionEvent, error) {
	finished, err := s.callFinished(callID)
	return cloneEvent(finished), err
}

func (s *Session) callFinished(callID string) (recording.ExecutionEvent, error) {
	started, err := s.nextEvent()
	if err != nil {
		return recording.ExecutionEvent{}, err
	}
	if started.CallID != callID || s.cursor+1 >= len(s.events) || !matchesCall(started, s.events[s.cursor+1]) {
		return recording.ExecutionEvent{}, &ReplayError{Kind: ErrKindUnexpectedCall, RunID: s.run.ID, Sequence: started.Sequence, Message: "no matching call at the cursor"}
	}
	return s.events[s.cursor+1], nil
}

// ConsumeCall advances past the current call pair after validating its ID.
func (s *Session) ConsumeCall(callID string) error {
	if _, err := s.callFinished(callID); err != nil {
		return err
	}
	s.cursor += 2
	return nil
}

func (s *Session) nextCallStarted(ctx context.Context, kind recording.EventKind) (recording.ExecutionEvent, error) {
	if s == nil {
		return recording.ExecutionEvent{}, invalidRecording("", 0, "call requires a replay session")
	}
	if ctx == nil {
		return recording.ExecutionEvent{}, invalidRecording(s.run.ID, 0, "call requires a context")
	}
	if err := ctx.Err(); err != nil {
		return recording.ExecutionEvent{}, err
	}
	started, err := s.NextEvent()
	if err != nil {
		return recording.ExecutionEvent{}, err
	}
	if started.Kind == kind {
		return started, nil
	}
	if expected := callKind(started.Kind); expected != "" {
		actual := callKind(kind)
		return recording.ExecutionEvent{}, requestMismatch(&Mismatch{
			RunID: started.RunID, Sequence: started.Sequence, CallKind: actual,
			Field: "call_kind", Expected: expected, Actual: actual,
		})
	}
	return recording.ExecutionEvent{}, &ReplayError{
		Kind: ErrKindUnexpectedCall, RunID: started.RunID, Sequence: started.Sequence,
		Message: fmt.Sprintf("cannot replay a %s call at %s", callKind(kind), started.Kind),
	}
}

func callKind(kind recording.EventKind) string {
	switch kind {
	case recording.EventModelCallStarted:
		return "model"
	case recording.EventToolCallStarted:
		return "tool"
	default:
		return ""
	}
}

func (s *Session) consumeCallResult(ctx context.Context, callID string) (recording.ExecutionEvent, error) {
	finished, err := s.NextCallFinished(callID)
	if err != nil {
		return recording.ExecutionEvent{}, err
	}
	if err := ctx.Err(); err != nil {
		return recording.ExecutionEvent{}, err
	}
	if err := s.ConsumeCall(callID); err != nil {
		return recording.ExecutionEvent{}, err
	}
	if finished.Error != nil {
		return recording.ExecutionEvent{}, NewRecordedCallError(*finished.Error)
	}
	return finished, nil
}

// ConsumeRunStarted advances past the initial run event.
func (s *Session) ConsumeRunStarted() error {
	event, err := s.nextEvent()
	if err != nil {
		return err
	}
	if s.cursor != 0 || event.Kind != recording.EventRunStarted {
		return &ReplayError{Kind: ErrKindUnexpectedCall, RunID: s.run.ID, Sequence: event.Sequence, Message: "expected the run start at the cursor"}
	}
	s.cursor++
	return nil
}

// ConsumeRunFinished advances past the final run event when it is next.
func (s *Session) ConsumeRunFinished() error {
	event, err := s.nextEvent()
	if err != nil {
		return err
	}
	if event.Kind != recording.EventRunFinished {
		return s.VerifyExhausted()
	}
	s.cursor++
	return nil
}

// VerifyExhausted reports the first event remaining in the session.
func (s *Session) VerifyExhausted() error {
	if s == nil {
		return invalidRecording("", 0, "session is nil")
	}
	if s.cursor == len(s.events) {
		return nil
	}
	next := s.events[s.cursor]
	return &ReplayError{
		Kind: ErrKindUnconsumedEvents, RunID: s.run.ID, Sequence: next.Sequence,
		Message: fmt.Sprintf("%d events remain; next kind is %s", len(s.events)-s.cursor, next.Kind),
	}
}

func cloneRun(run recording.Run) recording.Run {
	run.Config = slices.Clone(run.Config)
	run.Output = cloneMessagePtr(run.Output)
	run.Error = clonePointer(run.Error)
	run.RecordingError = clonePointer(run.RecordingError)
	run.FinishedAt = clonePointer(run.FinishedAt)
	return run
}

func cloneEvent(event recording.ExecutionEvent) recording.ExecutionEvent {
	event.ModelInput = clonePointer(event.ModelInput)
	if m := event.ModelInput; m != nil {
		m.Messages = slices.Clone(m.Messages)
		for i := range m.Messages {
			m.Messages[i] = cloneMessage(m.Messages[i])
		}
		m.Tools = slices.Clone(m.Tools)
		for i := range m.Tools {
			m.Tools[i].Parameters = slices.Clone(m.Tools[i].Parameters)
		}
		m.Parameters.Temperature = clonePointer(m.Parameters.Temperature)
		m.Parameters.TopP = clonePointer(m.Parameters.TopP)
		m.Parameters.MaxTokens = clonePointer(m.Parameters.MaxTokens)
	}
	event.ModelOutput = clonePointer(event.ModelOutput)
	if m := event.ModelOutput; m != nil {
		m.Message = cloneMessage(m.Message)
		m.Usage = clonePointer(m.Usage)
	}
	event.ToolInput = slices.Clone(event.ToolInput)
	event.ToolOutput = slices.Clone(event.ToolOutput)
	event.Output = cloneMessagePtr(event.Output)
	event.Error = clonePointer(event.Error)
	return event
}

func cloneMessagePtr(message *agentscope.Message) *agentscope.Message {
	if message == nil {
		return nil
	}
	copy := cloneMessage(*message)
	return &copy
}

func cloneMessage(message agentscope.Message) agentscope.Message {
	message.ToolCalls = slices.Clone(message.ToolCalls)
	for i := range message.ToolCalls {
		message.ToolCalls[i].Arguments = slices.Clone(message.ToolCalls[i].Arguments)
	}
	return message
}

func clonePointer[T any](pointer *T) *T {
	if pointer == nil {
		return nil
	}
	copy := *pointer
	return &copy
}
