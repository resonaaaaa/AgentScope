// Test coverage:
// - Snapshot loading, recording integrity, and historical run failures.
// - Cursor movement, call pairing, exhaustion, and snapshot copy isolation.
package replay_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
)

func sessionFixture() (recording.Run, []recording.ExecutionEvent) {
	const id = "run-session"
	start := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Second)
	answer := agentscope.Message{Role: agentscope.RoleAssistant, Content: "done"}
	call := agentscope.ToolCall{ID: "provider-call", Name: "lookup", Arguments: json.RawMessage(`{"id":1}`)}
	toolMessage := agentscope.Message{Role: agentscope.RoleAssistant, ToolCalls: []agentscope.ToolCall{call}}
	run := recording.Run{
		ID: id, Status: recording.RunSucceeded, RecordingStatus: recording.RecordingComplete,
		StartedAt: start, FinishedAt: &end, LastSequence: 6,
		Output: &answer, Config: json.RawMessage(`{"model":"stub"}`),
	}
	events := []recording.ExecutionEvent{
		{Kind: recording.EventRunStarted},
		{Kind: recording.EventModelCallStarted, CallID: "model-1", ModelInput: &agentscope.ModelRequest{
			Model: "stub", Messages: []agentscope.Message{toolMessage},
			Tools:      []agentscope.ToolDefinition{{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}},
			Parameters: agentscope.ModelParameters{Temperature: new(0.5), TopP: new(1.0), MaxTokens: new(10)},
		}},
		{Kind: recording.EventModelCallFinished, CallID: "model-1", ModelOutput: &agentscope.ModelResponse{
			Message: toolMessage, FinishReason: agentscope.FinishReasonToolCall, Usage: &agentscope.Usage{TotalTokens: 3},
		}},
		{Kind: recording.EventToolCallStarted, CallID: "tool-1", ToolName: "lookup", ToolInput: json.RawMessage(`{"id":1}`)},
		{Kind: recording.EventToolCallFinished, CallID: "tool-1", ToolName: "lookup", ToolOutput: json.RawMessage(`{"found":true}`)},
		{Kind: recording.EventRunFinished, Output: &answer, At: end},
	}
	for i := range events {
		events[i].RunID = id
		events[i].Sequence = uint64(i + 1)
		if events[i].At.IsZero() {
			events[i].At = start
		}
	}
	return run, events
}

func replayFailure(t *testing.T, err error, kind replay.ReplayErrorKind, runID string, sequence uint64) *replay.ReplayError {
	t.Helper()
	var failure *replay.ReplayError
	if !errors.As(err, &failure) {
		t.Fatalf("expected ReplayError, got %v", err)
	}
	if failure.Kind != kind || failure.RunID != runID || failure.Sequence != sequence {
		t.Fatalf("replay error = %#v, want kind=%q run=%q sequence=%d", failure, kind, runID, sequence)
	}
	return failure
}

func TestNewSessionRejectsInvalidRecording(t *testing.T) {
	for _, tt := range []struct {
		name     string
		sequence uint64
		edit     func(*recording.Run, *[]recording.ExecutionEvent)
	}{
		{"empty run ID", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.ID = "" }},
		{"whitespace run ID", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.ID = " run-session " }},
		{"pending", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.RecordingStatus = recording.RecordingPending }},
		{"recording failed", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.RecordingStatus = recording.RecordingFailed }},
		{"complete with recording error", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) {
			r.RecordingError = recording.RecordError(context.Canceled)
		}},
		{"missing last sequence", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.LastSequence = 0 }},
		{"too few events", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.LastSequence++ }},
		{"too many events", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.LastSequence-- }},
		{"missing finish time", 0, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.FinishedAt = nil }},
		{"empty snapshot", 0, func(r *recording.Run, e *[]recording.ExecutionEvent) { r.LastSequence, *e = 0, nil }},
		{"missing start boundary", 1, func(_ *recording.Run, e *[]recording.ExecutionEvent) { (*e)[0].Kind = recording.EventRunFinished }},
		{"wrong start time", 1, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.StartedAt = r.StartedAt.Add(time.Second) }},
		{"missing finish boundary", 6, func(_ *recording.Run, e *[]recording.ExecutionEvent) { (*e)[5].Kind = recording.EventRunStarted }},
		{"wrong finish time", 6, func(r *recording.Run, _ *[]recording.ExecutionEvent) { *r.FinishedAt = r.FinishedAt.Add(time.Second) }},
		{"unfinished run", 6, func(r *recording.Run, _ *[]recording.ExecutionEvent) { r.Status = recording.RunRunning }},
		{"different final output", 6, func(r *recording.Run, _ *[]recording.ExecutionEvent) {
			r.Output = &agentscope.Message{Role: agentscope.RoleAssistant, Content: "different"}
		}},
		{"failed run with different errors", 6, func(r *recording.Run, e *[]recording.ExecutionEvent) {
			setFailedRun(r, *e)
			(*e)[5].Error = recording.RecordError(context.DeadlineExceeded)
		}},
		{"wrong event run ID", 2, func(_ *recording.Run, e *[]recording.ExecutionEvent) { (*e)[1].RunID = "another-run" }},
		{"sequence gap", 3, func(_ *recording.Run, e *[]recording.ExecutionEvent) { (*e)[2].Sequence++ }},
		{"invalid payload", 2, func(_ *recording.Run, e *[]recording.ExecutionEvent) { (*e)[1].ModelInput = nil }},
		{"wrong finished call ID", 2, func(_ *recording.Run, e *[]recording.ExecutionEvent) { (*e)[2].CallID = "another-call" }},
		{"wrong finished tool name", 4, func(_ *recording.Run, e *[]recording.ExecutionEvent) { (*e)[4].ToolName = "another-tool" }},
		{"interleaved calls", 2, func(_ *recording.Run, e *[]recording.ExecutionEvent) {
			(*e)[2], (*e)[3] = (*e)[3], (*e)[2]
			(*e)[2].Sequence, (*e)[3].Sequence = 3, 4
		}},
		{"reused call ID", 4, func(_ *recording.Run, e *[]recording.ExecutionEvent) {
			(*e)[3].CallID, (*e)[4].CallID = "model-1", "model-1"
		}},
		{"missing call finish", 4, func(r *recording.Run, e *[]recording.ExecutionEvent) {
			(*e)[4] = (*e)[5]
			(*e)[4].Sequence = 5
			*e, r.LastSequence = (*e)[:5], 5
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run, events := sessionFixture()
			tt.edit(&run, &events)
			session, err := replay.NewSession(run, events)
			replayFailure(t, err, replay.ErrKindInvalidRecording, run.ID, tt.sequence)
			if session != nil {
				t.Fatal("invalid recording returned a session")
			}
		})
	}
}

func setFailedRun(run *recording.Run, events []recording.ExecutionEvent) {
	run.Status = recording.RunFailed
	run.Output = nil
	run.Error = recording.RecordError(context.Canceled)
	last := &events[len(events)-1]
	last.Output = nil
	last.Error = recording.RecordError(context.Canceled)
}

func TestNewSessionAcceptsCompleteFailedRun(t *testing.T) {
	run, events := sessionFixture()
	setFailedRun(&run, events)
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	want := *run.Error
	run.Error.Code = "changed input"
	session.Run().Error.Code = "changed copy"
	got := session.Run()
	if got.Status != recording.RunFailed || got.Output != nil || got.Error == nil || *got.Error != want {
		t.Fatalf("failed run = %#v, want original error %#v", got, want)
	}
}

type snapshotReaderFunc func(context.Context, string) (recording.Run, []recording.ExecutionEvent, error)

func (f snapshotReaderFunc) Snapshot(ctx context.Context, id string) (recording.Run, []recording.ExecutionEvent, error) {
	return f(ctx, id)
}

func TestOpenSession(t *testing.T) {
	run, events := sessionFixture()
	ctx := t.Context()
	reader := snapshotReaderFunc(func(gotCtx context.Context, id string) (recording.Run, []recording.ExecutionEvent, error) {
		if gotCtx != ctx || id != run.ID {
			t.Fatalf("unexpected snapshot request for %q", id)
		}
		return run, events, nil
	})
	session, err := replay.OpenSession(ctx, reader, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := session.Run(); got.ID != run.ID || got.LastSequence != run.LastSequence {
		t.Fatalf("unexpected run loaded: %#v", got)
	}

	sourceErr := errors.New("snapshot unavailable")
	failing := snapshotReaderFunc(func(context.Context, string) (recording.Run, []recording.ExecutionEvent, error) {
		return recording.Run{}, nil, sourceErr
	})
	_, err = replay.OpenSession(ctx, failing, run.ID)
	if !errors.Is(err, sourceErr) {
		t.Fatalf("reader error was lost: %v", err)
	}
	var replayErr *replay.ReplayError
	if errors.As(err, &replayErr) {
		t.Fatalf("storage read error was misclassified as ReplayError: %#v", replayErr)
	}

	corrupted := snapshotReaderFunc(func(context.Context, string) (recording.Run, []recording.ExecutionEvent, error) {
		return recording.Run{}, nil, fmt.Errorf("%w: missing event", recording.ErrInvalidRecording)
	})
	_, err = replay.OpenSession(ctx, corrupted, run.ID)
	replayFailure(t, err, replay.ErrKindInvalidRecording, run.ID, 0)

	unexpectedReader := snapshotReaderFunc(func(context.Context, string) (recording.Run, []recording.ExecutionEvent, error) {
		t.Fatal("reader called without valid inputs")
		return recording.Run{}, nil, nil
	})
	for _, tt := range []struct {
		name   string
		ctx    context.Context
		reader replay.SnapshotReader
		id     string
	}{
		{"nil context", nil, unexpectedReader, run.ID},
		{"nil reader", ctx, nil, run.ID},
		{"empty ID", ctx, unexpectedReader, ""},
		{"whitespace ID", ctx, unexpectedReader, " \t"},
		{"surrounding whitespace", ctx, unexpectedReader, run.ID + " "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := replay.OpenSession(tt.ctx, tt.reader, tt.id)
			replayFailure(t, err, replay.ErrKindInvalidRecording, tt.id, 0)
		})
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := replay.OpenSession(canceled, unexpectedReader, run.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("already canceled context = %v", err)
	}
	canceled, cancel = context.WithCancel(ctx)
	defer cancel()
	cancelingReader := snapshotReaderFunc(func(context.Context, string) (recording.Run, []recording.ExecutionEvent, error) {
		cancel()
		return run, events, nil
	})
	if _, err := replay.OpenSession(canceled, cancelingReader, run.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during snapshot = %v", err)
	}

	other := snapshotReaderFunc(func(context.Context, string) (recording.Run, []recording.ExecutionEvent, error) {
		return run, events, nil
	})
	_, err = replay.OpenSession(ctx, other, "another-run")
	replayFailure(t, err, replay.ErrKindInvalidRecording, "another-run", 0)
	run.LastSequence++
	_, err = replay.OpenSession(ctx, reader, run.ID)
	replayFailure(t, err, replay.ErrKindInvalidRecording, run.ID, 0)
}

func TestSessionCursor(t *testing.T) {
	run, events := sessionFixture()
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	assertNext := func(kind recording.EventKind, sequence uint64) {
		t.Helper()
		event, err := session.NextEvent()
		if err != nil || event.Kind != kind || event.Sequence != sequence {
			t.Fatalf("next event = %#v, %v; want %s at %d", event, err, kind, sequence)
		}
	}
	assertNext(recording.EventRunStarted, 1)
	assertNext(recording.EventRunStarted, 1)
	_, err = session.NextCallFinished("model-1")
	replayFailure(t, err, replay.ErrKindUnexpectedCall, run.ID, 1)
	if err := session.ConsumeRunStarted(); err != nil {
		t.Fatal(err)
	}
	replayFailure(t, session.ConsumeRunStarted(), replay.ErrKindUnexpectedCall, run.ID, 2)
	err = session.VerifyExhausted()
	remaining := replayFailure(t, err, replay.ErrKindUnconsumedEvents, run.ID, 2)
	if !strings.Contains(remaining.Message, "5 events") || !strings.Contains(remaining.Message, string(recording.EventModelCallStarted)) {
		t.Fatalf("missing remaining event details: %v", err)
	}
	replayFailure(t, session.ConsumeRunFinished(), replay.ErrKindUnconsumedEvents, run.ID, 2)
	for _, tc := range []struct {
		id       string
		started  recording.EventKind
		finished recording.EventKind
		sequence uint64
	}{
		{"model-1", recording.EventModelCallStarted, recording.EventModelCallFinished, 2},
		{"tool-1", recording.EventToolCallStarted, recording.EventToolCallFinished, 4},
	} {
		_, err := session.NextCallFinished("bad-id")
		replayFailure(t, err, replay.ErrKindUnexpectedCall, run.ID, tc.sequence)
		replayFailure(t, session.ConsumeCall("bad-id"), replay.ErrKindUnexpectedCall, run.ID, tc.sequence)
		finished, err := session.NextCallFinished(tc.id)
		if err != nil || finished.Kind != tc.finished || finished.Sequence != tc.sequence+1 || finished.CallID != tc.id {
			t.Fatalf("finish event = %#v, %v", finished, err)
		}
		assertNext(tc.started, tc.sequence)
		if err := session.ConsumeCall(tc.id); err != nil {
			t.Fatal(err)
		}
	}
	assertNext(recording.EventRunFinished, 6)
	if err := session.ConsumeRunFinished(); err != nil {
		t.Fatal(err)
	}
	if err := session.VerifyExhausted(); err != nil {
		t.Fatal(err)
	}
	_, err = session.NextEvent()
	replayFailure(t, err, replay.ErrKindUnexpectedCall, run.ID, 0)
}

func TestSessionOwnsRunAndEventCopies(t *testing.T) {
	run, events := sessionFixture()
	wantRun, wantEvents := sessionFixture()
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	editRun := func(run recording.Run) {
		run.Config[0] = '['
		run.Output.Content = "changed"
		*run.FinishedAt = time.Time{}
	}
	editEvent := func(event recording.ExecutionEvent) {
		switch event.Kind {
		case recording.EventModelCallStarted:
			req := event.ModelInput
			req.Messages[0].ToolCalls[0].Arguments[0] = '['
			req.Messages[0].Role = agentscope.RoleUser
			req.Tools[0].Parameters[0] = '['
			*req.Parameters.Temperature, *req.Parameters.TopP, *req.Parameters.MaxTokens = 0, 0, 0
		case recording.EventModelCallFinished:
			event.ModelOutput.Message.ToolCalls[0].Name = "changed"
			event.ModelOutput.Usage.TotalTokens = 0
		case recording.EventToolCallStarted:
			event.ToolInput[0] = '['
		case recording.EventToolCallFinished:
			event.ToolOutput[0] = '['
		case recording.EventRunFinished:
			event.Output.Content = "changed"
		}
	}
	editRun(run)
	for i := range events {
		editEvent(events[i])
	}
	events[0] = recording.ExecutionEvent{}
	editRun(session.Run())
	if got := session.Run(); !reflect.DeepEqual(got, wantRun) {
		t.Fatalf("run was modified: %#v", got)
	}
	checkEvent := func(read func() (recording.ExecutionEvent, error), want recording.ExecutionEvent) {
		t.Helper()
		got, err := read()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("event %d was modified: %#v, %v", want.Sequence, got, err)
		}
		editEvent(got)
		got, err = read()
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("event %d exposed mutable data: %#v, %v", want.Sequence, got, err)
		}
	}
	checkEvent(session.NextEvent, wantEvents[0])
	if err := session.ConsumeRunStarted(); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{1, 3} {
		checkEvent(session.NextEvent, wantEvents[i])
		callID := wantEvents[i].CallID
		checkEvent(func() (recording.ExecutionEvent, error) { return session.NextCallFinished(callID) }, wantEvents[i+1])
		if err := session.ConsumeCall(callID); err != nil {
			t.Fatal(err)
		}
	}
	checkEvent(session.NextEvent, wantEvents[5])
}

func TestSessionZeroCallsAndBoundaryErrors(t *testing.T) {
	run, events := sessionFixture()
	zeroEvents := []recording.ExecutionEvent{events[0], events[5]}
	zeroEvents[1].Sequence = 2
	run.LastSequence = 2

	session, err := replay.NewSession(run, zeroEvents)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.ConsumeRunStarted(); err != nil {
		t.Fatal(err)
	}
	if err := session.ConsumeRunFinished(); err != nil {
		t.Fatal(err)
	}
	if err := session.VerifyExhausted(); err != nil {
		t.Fatal(err)
	}
	replayFailure(t, session.ConsumeRunFinished(), replay.ErrKindUnexpectedCall, run.ID, 0)

	var nilSession *replay.Session
	for _, err := range []error{
		func() error { _, err := nilSession.NextEvent(); return err }(),
		func() error { _, err := nilSession.NextCallFinished("call-1"); return err }(),
		nilSession.ConsumeCall("call-1"),
		nilSession.ConsumeRunStarted(),
		nilSession.ConsumeRunFinished(),
		nilSession.VerifyExhausted(),
	} {
		replayFailure(t, err, replay.ErrKindInvalidRecording, "", 0)
	}
}

func TestSessionOwnsCallErrorCopies(t *testing.T) {
	run, events := sessionFixture()
	setFailedRun(&run, events)
	events[2].ModelOutput = nil
	events[2].Error = recording.RecordError(context.DeadlineExceeded)
	events[4].ToolOutput = nil
	events[4].Error = recording.RecordError(context.Canceled)
	wantEvents := make([]recording.ExecutionEvent, len(events))
	copy(wantEvents, events)
	wantModelErr := *events[2].Error
	wantToolErr := *events[4].Error

	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	events[2].Error.Code = "mutated-input"
	events[4].Error.Code = "mutated-input"

	if err := session.ConsumeRunStarted(); err != nil {
		t.Fatal(err)
	}
	modelFinished, err := session.NextCallFinished("model-1")
	if err != nil || modelFinished.Error == nil || *modelFinished.Error != wantModelErr {
		t.Fatalf("model finish error = %#v, %v", modelFinished.Error, err)
	}
	modelFinished.Error.Code = "mutated-copy"
	modelFinished2, err := session.NextCallFinished("model-1")
	if err != nil || modelFinished2.Error == nil || *modelFinished2.Error != wantModelErr {
		t.Fatalf("model finish error exposed mutable pointer: %#v, %v", modelFinished2.Error, err)
	}
	if err := session.ConsumeCall("model-1"); err != nil {
		t.Fatal(err)
	}

	toolFinished, err := session.NextCallFinished("tool-1")
	if err != nil || toolFinished.Error == nil || *toolFinished.Error != wantToolErr {
		t.Fatalf("tool finish error = %#v, %v", toolFinished.Error, err)
	}
	toolFinished.Error.Code = "mutated-copy"
	toolFinished2, err := session.NextCallFinished("tool-1")
	if err != nil || toolFinished2.Error == nil || *toolFinished2.Error != wantToolErr {
		t.Fatalf("tool finish error exposed mutable pointer: %#v, %v", toolFinished2.Error, err)
	}
}
