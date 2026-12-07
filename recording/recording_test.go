// Test coverage:
// - Error classification, run states, event payloads, CallID and tool-name pairing, and snapshots.
// - Model and tool recording, failure isolation, and fail-closed behavior.
// - Invalid metadata, canceled contexts, incomplete calls, and retryable finishes.
package recording

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

type fakeModel struct {
	calls int
	err   error
}

func testRun(id string) Run {
	return Run{ID: id, AgentType: "test", AgentVersion: "1.0"}
}

func (m *fakeModel) Generate(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	m.calls++
	return agentscope.ModelResponse{Message: agentscope.Message{Role: agentscope.RoleAssistant, Content: "answer"}}, m.err
}

type fakeTool struct {
	calls int
	err   error
}

func (t *fakeTool) Execute(context.Context, json.RawMessage) (json.RawMessage, error) {
	t.calls++
	return json.RawMessage(`{"found":true}`), t.err
}

type semanticTestError struct {
	kind agentscope.ErrorKind
	code string
}

func (e semanticTestError) Error() string                   { return "secret provider message" }
func (e semanticTestError) ErrorKind() agentscope.ErrorKind { return e.kind }
func (e semanticTestError) ErrorCode() string               { return e.code }

func TestRecordError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		kind agentscope.ErrorKind
		code string
	}{
		{"canceled", fmt.Errorf("wrapped: %w", context.Canceled), agentscope.ErrorKindCanceled, "context.canceled"},
		{"deadline", fmt.Errorf("wrapped: %w", context.DeadlineExceeded), agentscope.ErrorKindTimeout, "context.deadline_exceeded"},
		{"semantic", fmt.Errorf("wrapped: %w", semanticTestError{kind: agentscope.ErrorKindProvider, code: "provider.429"}), agentscope.ErrorKindProvider, "provider.429"},
		{"semantic empty kind fallback", fmt.Errorf("wrapped: %w", semanticTestError{kind: "", code: "custom.code"}), agentscope.ErrorKindUnknown, "custom.code"},
		{"unknown", errors.New("secret unknown message"), agentscope.ErrorKindUnknown, ""},
	}
	if RecordError(nil) != nil {
		t.Fatal("nil error must produce nil record")
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record := RecordError(tt.err)
			if record.Kind != tt.kind || record.Code != tt.code {
				t.Fatalf("got %#v", record)
			}
			if strings.Contains(record.Message, "secret") {
				t.Fatalf("stored raw error text: %q", record.Message)
			}
		})
	}
}

func TestRecordedRunAndCallBoundaries(t *testing.T) {
	ctx := context.Background()
	recorder := &InMemoryRecorder{}
	model := &fakeModel{}
	tool := &fakeTool{}
	request := agentscope.ModelRequest{Model: "fake", Messages: []agentscope.Message{{Role: agentscope.RoleUser, Content: "hello"}}}
	runInput := testRun("run-1")
	runInput.Config = json.RawMessage(`{"model":"fake"}`)
	output, err := RecordRun(ctx, recorder, runInput, func(ctx context.Context) (agentscope.Message, error) {
		wrappedModel, err := NewRecordingModel(model, recorder, "run-1")
		if err != nil {
			return agentscope.Message{}, err
		}
		wrappedTool, err := NewRecordingToolExecutor("lookup", tool, recorder, "run-1")
		if err != nil {
			return agentscope.Message{}, err
		}
		response, err := wrappedModel.Generate(ctx, request)
		if err != nil {
			return agentscope.Message{}, err
		}
		_, err = wrappedTool.Execute(ctx, json.RawMessage(`{"id":"P1"}`))
		return response.Message, err
	})
	if err != nil || output.Content != "answer" || model.calls != 1 || tool.calls != 1 {
		t.Fatalf("output=%#v err=%v model=%d tool=%d", output, err, model.calls, tool.calls)
	}
	runSnapshot, err := recorder.Snapshot(ctx, "run-1")
	run := runSnapshot.Run
	events := runSnapshot.Events
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != RunSucceeded || run.RecordingStatus != RecordingComplete || run.Output == nil || run.FinishedAt == nil {
		t.Fatalf("run=%#v", run)
	}
	want := []EventKind{EventRunStarted, EventModelCallStarted, EventModelCallFinished, EventToolCallStarted, EventToolCallFinished, EventRunFinished}
	if len(events) != len(want) {
		t.Fatalf("events=%d", len(events))
	}
	if run.LastSequence != uint64(len(want)) {
		t.Fatalf("last sequence = %d, want %d", run.LastSequence, len(want))
	}
	for i, event := range events {
		if event.Kind != want[i] || event.Sequence != uint64(i+1) || event.At.IsZero() {
			t.Fatalf("event %d=%#v", i, event)
		}
	}
	if events[1].CallID == "" || events[1].CallID != events[2].CallID || events[3].CallID == "" || events[3].CallID != events[4].CallID || events[1].CallID == events[3].CallID {
		t.Fatal("call IDs do not form distinct pairs")
	}
	if events[1].ModelInput.Messages[0].Content != "hello" || events[2].ModelOutput.Message.Content != "answer" || events[3].ToolName != "lookup" || string(events[4].ToolOutput) != `{"found":true}` {
		t.Fatal("boundary payloads missing")
	}
	if events[4].ToolName != "lookup" {
		t.Fatal("finished tool name missing")
	}
	events[1].ModelInput.Messages[0].Content = "changed"
	run.Output.Content = "changed"
	againSnapshot, err := recorder.Snapshot(ctx, "run-1")
	again := againSnapshot.Run
	againEvents := againSnapshot.Events
	if err != nil || again.Output.Content != "answer" || againEvents[1].ModelInput.Messages[0].Content != "hello" {
		t.Fatal("snapshot exposed mutable recorder data")
	}
}

func TestSnapshotRejectsNilAndCanceledContexts(t *testing.T) {
	r := &InMemoryRecorder{}
	const runID = "run-snapshot-context"
	if err := r.StartRun(t.Context(), testRun(runID)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Snapshot(nil, runID); err == nil {
		t.Fatal("snapshot accepted a nil context")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if snapshot, err := r.Snapshot(ctx, runID); !errors.Is(err, context.Canceled) || snapshot.Run.ID != "" || snapshot.Events != nil {
		t.Fatalf("canceled snapshot returned run=%q events=%d err=%v", snapshot.Run.ID, len(snapshot.Events), err)
	}
}

type failingRecorder struct {
	inner      *InMemoryRecorder
	failAt     EventKind
	failFinish bool
}

func (r *failingRecorder) StartRun(ctx context.Context, run Run) error {
	return r.inner.StartRun(ctx, run)
}
func (r *failingRecorder) FinishRun(ctx context.Context, id string, output *agentscope.Message, runErr error) error {
	if r.failFinish {
		return errors.New("finish unavailable")
	}
	return r.inner.FinishRun(ctx, id, output, runErr)
}
func (r *failingRecorder) Append(ctx context.Context, event ExecutionEvent) error {
	if event.Kind == r.failAt {
		return errors.New("disk unavailable")
	}
	return r.inner.Append(ctx, event)
}

func TestRecordingModelFailsClosed(t *testing.T) {
	for _, failAt := range []EventKind{EventModelCallStarted, EventModelCallFinished} {
		t.Run(string(failAt), func(t *testing.T) {
			inner := &InMemoryRecorder{}
			if err := inner.StartRun(context.Background(), testRun("run-model")); err != nil {
				t.Fatal(err)
			}
			model := &fakeModel{}
			wrapped, err := NewRecordingModel(model, &failingRecorder{inner: inner, failAt: failAt}, "run-model")
			if err != nil {
				t.Fatal(err)
			}
			result, err := wrapped.Generate(context.Background(), agentscope.ModelRequest{Model: "fake"})
			var writeErr *WriteError
			if !errors.As(err, &writeErr) || result.Message.Content != "" {
				t.Fatalf("result=%#v err=%v", result, err)
			}
			wantCalls := 1
			if failAt == EventModelCallStarted {
				wantCalls = 0
			}
			if model.calls != wantCalls {
				t.Fatalf("underlying model calls=%d", model.calls)
			}
		})
	}
}

func TestRecordingToolFailsClosed(t *testing.T) {
	for _, failAt := range []EventKind{EventToolCallStarted, EventToolCallFinished} {
		t.Run(string(failAt), func(t *testing.T) {
			inner := &InMemoryRecorder{}
			if err := inner.StartRun(context.Background(), testRun("run-tool")); err != nil {
				t.Fatal(err)
			}
			tool := &fakeTool{}
			wrapped, err := NewRecordingToolExecutor("lookup", tool, &failingRecorder{inner: inner, failAt: failAt}, "run-tool")
			if err != nil {
				t.Fatal(err)
			}
			result, err := wrapped.Execute(context.Background(), json.RawMessage(`{}`))
			var writeErr *WriteError
			if !errors.As(err, &writeErr) || result != nil {
				t.Fatalf("result=%s err=%v", result, err)
			}
			wantCalls := 1
			if failAt == EventToolCallStarted {
				wantCalls = 0
			}
			if tool.calls != wantCalls {
				t.Fatalf("underlying tool calls=%d", tool.calls)
			}
		})
	}
}

func TestBusinessFailureCanCompleteRecording(t *testing.T) {
	recorder := &InMemoryRecorder{}
	secret := errors.New("secret business detail")
	_, err := RecordRun(context.Background(), recorder, testRun("run-failure"), func(ctx context.Context) (agentscope.Message, error) {
		wrapped, err := NewRecordingModel(&fakeModel{err: secret}, recorder, "run-failure")
		if err != nil {
			return agentscope.Message{}, err
		}
		_, err = wrapped.Generate(ctx, agentscope.ModelRequest{Model: "fake"})
		return agentscope.Message{}, err
	})
	if !errors.Is(err, secret) {
		t.Fatalf("business error lost: %v", err)
	}
	runSnapshot, err := recorder.Snapshot(t.Context(), "run-failure")
	run := runSnapshot.Run
	events := runSnapshot.Events
	if err != nil || run.Status != RunFailed || run.RecordingStatus != RecordingComplete || len(events) != 4 || events[2].Error == nil {
		t.Fatalf("run=%#v events=%#v err=%v", run, events, err)
	}
	data, err := json.Marshal(events)
	if err != nil || strings.Contains(string(data), "secret") {
		t.Fatalf("raw error leaked into recording: %s %v", data, err)
	}
}

func TestRunFinishFailureWithholdsSuccessfulOutput(t *testing.T) {
	r := &failingRecorder{inner: &InMemoryRecorder{}, failFinish: true}
	output, err := RecordRun(context.Background(), r, testRun("run-finish"), func(context.Context) (agentscope.Message, error) {
		return agentscope.Message{Role: agentscope.RoleAssistant, Content: "answer"}, nil
	})
	var writeErr *WriteError
	if !errors.As(err, &writeErr) || output.Content != "" {
		t.Fatalf("output=%#v err=%v", output, err)
	}
}

func TestRecordingFailuresPreserveOriginalErrors(t *testing.T) {
	original := fmt.Errorf("model canceled: %w", context.Canceled)
	writeCause := errors.New("storage unavailable")
	for _, kind := range []EventKind{EventModelCallFinished, EventToolCallFinished} {
		t.Run(string(kind), func(t *testing.T) {
			inner := &InMemoryRecorder{}
			if err := inner.StartRun(context.Background(), testRun("dual-error")); err != nil {
				t.Fatal(err)
			}
			r := &failingRecorder{inner: inner, failAt: kind}
			var err error
			if kind == EventModelCallFinished {
				wrapped, _ := NewRecordingModel(&fakeModel{err: original}, r, "dual-error")
				_, err = wrapped.Generate(context.Background(), agentscope.ModelRequest{Model: "fake"})
			} else {
				wrapped, _ := NewRecordingToolExecutor("lookup", &fakeTool{err: original}, r, "dual-error")
				_, err = wrapped.Execute(context.Background(), json.RawMessage(`{}`))
			}
			var writeErr *WriteError
			if !errors.Is(err, original) || !errors.As(err, &writeErr) || RecordError(err).Kind != agentscope.ErrorKindRecording {
				t.Fatalf("lost dual error: %v", err)
			}
		})
	}
	if got := RecordError(errors.Join(original, &WriteError{Stage: "test", Cause: writeCause})); got.Kind != agentscope.ErrorKindRecording || got.Code != "recording.test" {
		t.Fatalf("write error did not take priority: %#v", got)
	}
	r := &failingRecorder{inner: &InMemoryRecorder{}, failFinish: true}
	_, err := RecordRun(context.Background(), r, testRun("run-dual"), func(context.Context) (agentscope.Message, error) {
		return agentscope.Message{}, original
	})
	var writeErr *WriteError
	if !errors.Is(err, original) || !errors.As(err, &writeErr) {
		t.Fatalf("run finish lost original error: %v", err)
	}
	inner := &InMemoryRecorder{}
	r = &failingRecorder{inner: inner, failAt: EventToolCallFinished}
	_, err = RecordRun(context.Background(), r, testRun("run-dual-snapshot"), func(ctx context.Context) (agentscope.Message, error) {
		wrapped, _ := NewRecordingToolExecutor("lookup", &fakeTool{err: original}, r, "run-dual-snapshot")
		_, callErr := wrapped.Execute(ctx, json.RawMessage(`{}`))
		return agentscope.Message{}, callErr
	})
	if !errors.Is(err, original) || !errors.As(err, &writeErr) {
		t.Fatalf("run lost dual error: %v", err)
	}
	runSnapshot, snapErr := inner.Snapshot(t.Context(), "run-dual-snapshot")
	run := runSnapshot.Run
	if snapErr != nil || run.Error == nil || run.Error.Kind != agentscope.ErrorKindCanceled || run.RecordingError == nil || run.RecordingError.Kind != agentscope.ErrorKindRecording {
		t.Fatalf("run did not separate errors: %#v %v", run, snapErr)
	}
}

func TestEventPayloadValidation(t *testing.T) {
	base := ExecutionEvent{RunID: "run", Sequence: 1, At: time.Now().UTC(), CallID: "call"}
	tests := []ExecutionEvent{
		{RunID: "run", Sequence: 1, At: base.At, Kind: EventModelCallStarted, CallID: "call"},
		{RunID: "run", Sequence: 1, At: base.At, Kind: EventModelCallFinished, CallID: "call"},
		{RunID: "run", Sequence: 1, At: base.At, Kind: EventToolCallStarted, CallID: "call", ToolName: "tool", ToolInput: json.RawMessage(`[]`)},
		{RunID: "run", Sequence: 1, At: base.At, Kind: EventToolCallFinished, CallID: "call", ToolName: "tool"},
		{RunID: "run", Sequence: 1, At: base.At, Kind: EventRunFinished},
		{RunID: "run", Sequence: 1, At: base.At, Kind: "unknown"},
	}
	for _, event := range tests {
		if err := event.Validate(); err == nil {
			t.Fatalf("accepted invalid %s payload", event.Kind)
		}
	}
	valid := ExecutionEvent{RunID: "run", Sequence: 1, At: base.At, Kind: EventToolCallFinished, CallID: "call", ToolName: "tool", Error: RecordError(errors.New("failed"))}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	valid.Sequence = 0
	if err := valid.Validate(); err == nil {
		t.Fatal("accepted zero event sequence")
	}
}

func TestStartRunRequiresAgentMetadata(t *testing.T) {
	for _, run := range []Run{
		{ID: "run", AgentVersion: "1.0"},
		{ID: "run", AgentType: "test"},
		{ID: "run", AgentType: " test", AgentVersion: "1.0"},
		{ID: "run", AgentType: "test", AgentVersion: "1.0 "},
	} {
		r := &InMemoryRecorder{}
		if err := r.StartRun(context.Background(), run); err == nil {
			t.Fatalf("accepted invalid metadata: %#v", run)
		}
	}
}

func TestAppendAssignsSequenceBeforeValidation(t *testing.T) {
	r := &InMemoryRecorder{}
	ctx := context.Background()
	if err := r.StartRun(ctx, testRun("run-sequence")); err != nil {
		t.Fatal(err)
	}
	event := ExecutionEvent{RunID: "run-sequence", Sequence: 99, Kind: EventToolCallStarted, CallID: "call", ToolName: "lookup", ToolInput: json.RawMessage(`{}`)}
	if err := r.Append(ctx, event); err != nil {
		t.Fatal(err)
	}
	runSnapshot, err := r.Snapshot(ctx, "run-sequence")
	run := runSnapshot.Run
	events := runSnapshot.Events
	if err != nil || run.LastSequence != 2 || len(events) != 2 || events[1].Sequence != 2 {
		t.Fatalf("sequence was not assigned: last=%d events=%#v err=%v", run.LastSequence, events, err)
	}
}

func TestFinishRunKeepsStateOnPreflightFailure(t *testing.T) {
	r := &InMemoryRecorder{}
	ctx := context.Background()
	if err := r.StartRun(ctx, testRun("run-retry")); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	badOutput := &agentscope.Message{Role: agentscope.RoleAssistant, ToolCalls: []agentscope.ToolCall{{Arguments: json.RawMessage(`{`)}}}
	for _, attempt := range []struct {
		ctx    context.Context
		output *agentscope.Message
	}{
		{canceled, &agentscope.Message{Role: agentscope.RoleAssistant}},
		{ctx, badOutput},
		{ctx, nil},
	} {
		if err := r.FinishRun(attempt.ctx, "run-retry", attempt.output, nil); err == nil {
			t.Fatal("finish preflight failure accepted")
		}
		runSnapshot, err := r.Snapshot(ctx, "run-retry")
		run := runSnapshot.Run
		events := runSnapshot.Events
		if err != nil || run.Status != RunRunning || run.RecordingStatus != RecordingPending || run.FinishedAt != nil || run.Output != nil || run.Error != nil || run.RecordingError != nil || len(events) != 1 {
			t.Fatalf("finish partially committed: run=%#v events=%d err=%v", run, len(events), err)
		}
	}
	if err := r.FinishRun(ctx, "run-retry", &agentscope.Message{Role: agentscope.RoleAssistant}, nil); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
}

func TestFinishRunSeparatesExecutionAndRecordingErrors(t *testing.T) {
	writeErr := &WriteError{Stage: "model_call_started", Cause: errors.New("storage unavailable")}
	for _, tc := range []struct {
		id        string
		runErr    error
		wantState RunStatus
		wantError bool
	}{
		{"record-only", writeErr, RunFailed, false},
		{"both", errors.Join(context.Canceled, writeErr), RunFailed, true},
	} {
		r := &InMemoryRecorder{}
		ctx := context.Background()
		if err := r.StartRun(ctx, testRun(tc.id)); err != nil {
			t.Fatal(err)
		}
		if err := r.FinishRun(ctx, tc.id, nil, tc.runErr); err == nil {
			t.Fatal("failed recording returned success")
		}
		runSnapshot, err := r.Snapshot(ctx, tc.id)
		run := runSnapshot.Run
		events := runSnapshot.Events
		if err != nil || run.Status != tc.wantState || (run.Error != nil) != tc.wantError || run.RecordingStatus != RecordingFailed || run.RecordingError == nil || run.RecordingError.Kind != agentscope.ErrorKindRecording || run.FinishedAt == nil || len(events) != 2 {
			t.Fatalf("errors not separated: run=%#v events=%#v err=%v", run, events, err)
		}
	}
}

func TestRecordRunMarksLoopStoppedByRecordingFailureAsFailed(t *testing.T) {
	inner := &InMemoryRecorder{}
	recorder := &failingRecorder{inner: inner, failAt: EventModelCallFinished}
	model := &fakeModel{}
	output, err := RecordRun(context.Background(), recorder, testRun("run-recording-stop"), func(ctx context.Context) (agentscope.Message, error) {
		wrapped, newErr := NewRecordingModel(model, recorder, "run-recording-stop")
		if newErr != nil {
			return agentscope.Message{}, newErr
		}
		response, callErr := wrapped.Generate(ctx, agentscope.ModelRequest{Model: "fake"})
		return response.Message, callErr
	})
	var writeErr *WriteError
	if !errors.As(err, &writeErr) || output.Content != "" || model.calls != 1 {
		t.Fatalf("output=%#v err=%v model calls=%d", output, err, model.calls)
	}
	runSnapshot, snapErr := inner.Snapshot(t.Context(), "run-recording-stop")
	run := runSnapshot.Run
	if snapErr != nil || run.Status != RunFailed || run.RecordingStatus != RecordingFailed || run.Error != nil || run.RecordingError == nil {
		t.Fatalf("run=%#v err=%v", run, snapErr)
	}
}

func TestIncompleteCallsMarkRecordingFailed(t *testing.T) {
	r := &InMemoryRecorder{}
	ctx := context.Background()
	if err := r.StartRun(ctx, testRun("run-incomplete")); err != nil {
		t.Fatal(err)
	}
	if err := r.Append(ctx, ExecutionEvent{RunID: "run-incomplete", Kind: EventToolCallStarted, CallID: "call-1", ToolName: "lookup", ToolInput: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if err := r.FinishRun(ctx, "run-incomplete", &agentscope.Message{Role: agentscope.RoleAssistant}, nil); err == nil {
		t.Fatal("incomplete recording returned success")
	}
	runSnapshot, err := r.Snapshot(ctx, "run-incomplete")
	run := runSnapshot.Run
	if err != nil || run.Status != RunSucceeded || run.RecordingStatus != RecordingFailed || run.RecordingError == nil {
		t.Fatalf("run=%#v err=%v", run, err)
	}
}

func TestAppendCanceledContextDoesNotFailCompletedRecording(t *testing.T) {
	r := &InMemoryRecorder{}
	ctx := context.Background()
	if err := r.StartRun(ctx, testRun("run-completed")); err != nil {
		t.Fatal(err)
	}
	if err := r.FinishRun(ctx, "run-completed", &agentscope.Message{Role: agentscope.RoleAssistant}, nil); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err := r.Append(canceled, ExecutionEvent{RunID: "run-completed"})
	if err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("expected non-pending error, got %v", err)
	}
	runSnapshot, err := r.Snapshot(ctx, "run-completed")
	run := runSnapshot.Run
	events := runSnapshot.Events
	if err != nil || run.RecordingStatus != RecordingComplete || run.RecordingError != nil || len(events) != 2 {
		t.Fatalf("completed recording changed: run=%#v events=%d err=%v", run, len(events), err)
	}
}

func TestAppendFailurePreservesRecordingError(t *testing.T) {
	for _, canceledContext := range []bool{false, true} {
		r := &InMemoryRecorder{}
		ctx := context.Background()
		if err := r.StartRun(ctx, testRun("run-existing-error")); err != nil {
			t.Fatal(err)
		}
		original := RecordError(&WriteError{Stage: "first", Cause: errors.New("first recording error")})
		r.runs["run-existing-error"].run.RecordingError = original
		if canceledContext {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			cancel()
		}
		if err := r.Append(ctx, ExecutionEvent{RunID: "run-existing-error"}); err == nil {
			t.Fatal("invalid append accepted")
		}
		runSnapshot, err := r.Snapshot(t.Context(), "run-existing-error")
		run := runSnapshot.Run
		events := runSnapshot.Events
		if err != nil || run.RecordingStatus != RecordingFailed || run.RecordingError == nil || *run.RecordingError != *original || len(events) != 1 {
			t.Fatalf("original recording error changed: run=%#v events=%d err=%v", run, len(events), err)
		}
	}
}

func TestRejectUnpairedCallAndInvalidNames(t *testing.T) {
	r := &InMemoryRecorder{}
	ctx := context.Background()
	if err := r.Append(ctx, ExecutionEvent{
		RunID:       "run-order",
		Kind:        EventModelCallFinished,
		CallID:      "missing",
		ModelOutput: &agentscope.ModelResponse{},
	}); err == nil {
		t.Fatal("unpaired finish accepted")
	}
	if _, err := NewRecordingModel(&fakeModel{}, r, " run-order"); err == nil {
		t.Fatal("invalid run ID accepted")
	}
	if _, err := NewRecordingToolExecutor(" lookup", &fakeTool{}, r, "run-order"); err == nil {
		t.Fatal("invalid tool name accepted")
	}
}

func TestAppendRejectsReusedCompletedCallID(t *testing.T) {
	r := &InMemoryRecorder{}
	ctx := context.Background()
	const runID = "run-reused-call"
	if err := r.StartRun(ctx, testRun(runID)); err != nil {
		t.Fatal(err)
	}
	if err := r.Append(ctx, ExecutionEvent{
		RunID: runID, Kind: EventModelCallStarted, CallID: "call-1",
		ModelInput: &agentscope.ModelRequest{Model: "fake"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Append(ctx, ExecutionEvent{
		RunID: runID, Kind: EventModelCallFinished, CallID: "call-1",
		ModelOutput: &agentscope.ModelResponse{},
	}); err != nil {
		t.Fatal(err)
	}
	err := r.Append(ctx, ExecutionEvent{
		RunID: runID, Kind: EventModelCallStarted, CallID: "call-1",
		ModelInput: &agentscope.ModelRequest{Model: "fake"},
	})
	if err == nil || !strings.Contains(err.Error(), "already used") {
		t.Fatalf("reused CallID error = %v", err)
	}
	runSnapshot, err := r.Snapshot(ctx, runID)
	run := runSnapshot.Run
	events := runSnapshot.Events
	if err != nil || run.RecordingStatus != RecordingFailed || run.RecordingError == nil || len(events) != 3 {
		t.Fatalf("run=%#v events=%#v err=%v", run, events, err)
	}
}

func TestAppendRejectsMismatchedFinishedToolName(t *testing.T) {
	r := &InMemoryRecorder{}
	ctx := context.Background()
	const runID = "run-tool-name-mismatch"
	if err := r.StartRun(ctx, testRun(runID)); err != nil {
		t.Fatal(err)
	}
	if err := r.Append(ctx, ExecutionEvent{
		RunID: runID, Kind: EventToolCallStarted, CallID: "call-1",
		ToolName: "lookup", ToolInput: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	err := r.Append(ctx, ExecutionEvent{
		RunID: runID, Kind: EventToolCallFinished, CallID: "call-1",
		ToolName: "other_tool", ToolOutput: json.RawMessage(`{}`),
	})
	if err == nil || !strings.Contains(err.Error(), "no matching start") {
		t.Fatalf("mismatched ToolName error = %v", err)
	}
	runSnapshot, err := r.Snapshot(ctx, runID)
	run := runSnapshot.Run
	events := runSnapshot.Events
	if err != nil || run.RecordingStatus != RecordingFailed || run.RecordingError == nil || len(events) != 2 {
		t.Fatalf("run=%#v events=%#v err=%v", run, events, err)
	}
}

type finishContextRecorder struct {
	inner     *InMemoryRecorder
	finishCtx context.Context
}

func (r *finishContextRecorder) StartRun(ctx context.Context, run Run) error {
	return r.inner.StartRun(ctx, run)
}

func (r *finishContextRecorder) Append(ctx context.Context, event ExecutionEvent) error {
	return r.inner.Append(ctx, event)
}

func (r *finishContextRecorder) FinishRun(ctx context.Context, runID string, output *agentscope.Message, runErr error) error {
	r.finishCtx = ctx
	return r.inner.FinishRun(ctx, runID, output, runErr)
}

func TestRecordRunFinishContextHasBoundedDeadline(t *testing.T) {
	type ctxKey struct{}
	base := context.WithValue(context.Background(), ctxKey{}, "trace-1")
	ctx, cancel := context.WithCancel(base)
	recorder := &finishContextRecorder{inner: &InMemoryRecorder{}}

	_, err := RecordRun(ctx, recorder, testRun("run-finish-deadline"), func(context.Context) (agentscope.Message, error) {
		cancel()
		return agentscope.Message{}, context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if recorder.finishCtx == nil {
		t.Fatal("FinishRun did not receive a context")
	}
	if recorder.finishCtx.Value(ctxKey{}) != "trace-1" {
		t.Fatal("FinishRun context lost parent values")
	}
	if _, hasDeadline := recorder.finishCtx.Deadline(); !hasDeadline {
		t.Fatal("FinishRun context has no deadline")
	}
	if !errors.Is(recorder.finishCtx.Err(), context.Canceled) {
		t.Fatalf("expected finish context to be canceled after RecordRun returned, got %v", recorder.finishCtx.Err())
	}
}
