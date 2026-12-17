package agentscope

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type testWriter func(context.Context, ExecutionEvent) error

func (f testWriter) Append(ctx context.Context, e ExecutionEvent) error { return f(ctx, e) }

type testReader struct{}

func (testReader) Snapshot(context.Context, string) ([]ExecutionEvent, error) { return nil, nil }

var success = RunOutcome{Status: RunStatusSucceeded}

func TestRunFinishCleanupContext(t *testing.T) {
	for _, timing := range []string{"before Finish", "during final write"} {
		t.Run(timing, func(t *testing.T) {
			type contextKey struct{}
			caller, cancel := context.WithCancel(context.WithValue(t.Context(), contextKey{}, "request"))
			defer cancel()
			var writes int
			scope, run := startTestRun(t, t.Context(), func(ctx context.Context, event ExecutionEvent) error {
				if event.Kind != EventRunFinished {
					return nil
				}
				writes++
				cancel()
				if ctx.Err() != nil || ctx.Value(contextKey{}) != "request" {
					t.Fatalf("cleanup context lost values or inherited cancellation: %v", ctx.Err())
				}
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 10*time.Second {
					t.Fatalf("unexpected cleanup deadline: %v", deadline)
				}
				return nil
			})
			if timing == "before Finish" {
				cancel()
			}
			requireKind(t, run.Finish(caller, success), nil)
			if writes != 1 {
				t.Fatalf("final writes = %d, want 1", writes)
			}
			requireKind(t, scope.Close(), nil)
		})
	}
}

func TestSDKErrorIncludesCause(t *testing.T) {
	cause := errors.New("storage unavailable")
	err := &SDKError{Kind: ErrRecording, Operation: "Finish", Stage: FailureStageRunFinish, Cause: cause}
	for _, part := range []string{ErrRecording.Error(), cause.Error()} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("Error() = %q, want %q", err.Error(), part)
		}
	}
	requireKind(t, err, ErrRecording)
	requireKind(t, err, cause)
	if errors.Unwrap(err) != cause {
		t.Fatal("Unwrap did not return the original cause")
	}
}

func TestRunFinalizationBoundary(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	scope, run := startTestRun(t, t.Context(), func(_ context.Context, e ExecutionEvent) error {
		if e.Kind == EventRunFinished {
			close(entered)
			<-release
			return errors.New("finish rejected")
		}
		return nil
	})
	done := make(chan error, 1)
	go func() { done <- run.Finish(t.Context(), success) }()
	<-entered
	requireKind(t, scope.Close(), ErrScopeHasActiveRuns)
	requireKind(t, run.Finish(t.Context(), success), ErrRunNotOpen)
	_, err := run.beginOperation(t.Context(), ExecutionEvent{Kind: "started"})
	requireKind(t, err, ErrRunNotOpen)
	close(release)
	requireKind(t, <-done, ErrRecording)
	requireKind(t, scope.Close(), nil)
}

func TestUnknownCommitIsRunLocal(t *testing.T) {
	var attempts int
	var blockedID string
	scope, run := startTestRun(t, t.Context(), func(_ context.Context, e ExecutionEvent) error {
		if e.RunID == blockedID {
			attempts++
			return ErrCommitUnknown
		}
		return nil
	})
	blockedID = run.ID()
	_, err := run.beginOperation(t.Context(), ExecutionEvent{Kind: "started"})
	requireKind(t, err, ErrCommitUnknown)
	requireKind(t, run.Finish(t.Context(), success), ErrCommitUnknown)
	if attempts != 2 || run.state != runFinishFailed {
		t.Fatalf("attempts %d, state %v", attempts, run.state)
	}
	other, err := scope.StartRun(t.Context(), RunOptions{})
	requireKind(t, err, nil)
	requireKind(t, other.Finish(t.Context(), success), nil)
	requireKind(t, scope.Close(), nil)
}

func requireKind(t *testing.T, err, kind error) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("got %v, want %v", err, kind)
	}
}

func startTestRun(t *testing.T, ctx context.Context, writer testWriter) (*Scope, *Run) {
	t.Helper()
	scope, err := NewScope(ScopeConfig{Mode: ModeRecord, Recorder: writer})
	requireKind(t, err, nil)
	run, err := scope.StartRun(ctx, RunOptions{})
	requireKind(t, err, nil)
	return scope, run
}

func TestSDKConfigAndLifecycle(t *testing.T) {
	for _, config := range []ScopeConfig{{}, {Mode: "bad"}, {Mode: ModeRecord}, {Mode: ModeReplay}, {Mode: ModeRecord, Recorder: testWriter(nil)}} {
		_, err := NewScope(config)
		requireKind(t, err, ErrInvalidConfig)
		var sdk *SDKError
		if !errors.As(err, &sdk) || sdk.Stage != FailureStageValidation {
			t.Fatal(err)
		}
	}
	registry := new(ToolRegistry)
	executor := ToolExecutorFunc(func(context.Context, ToolCallRequest) (ToolResult, error) { return ToolResult{}, nil })
	requireKind(t, registry.Register(ToolDefinition{Name: "z", Parameters: json.RawMessage("{}")}, executor), nil)
	requireKind(t, registry.Register(ToolDefinition{Name: "a", Parameters: json.RawMessage("{}")}, executor), nil)
	scope, err := NewScope(ScopeConfig{Mode: ModeLive, ToolRegistry: registry})
	requireKind(t, err, nil)
	snapshot := scope.ToolRegistry()
	requireKind(t, snapshot.Register(ToolDefinition{Name: "other", Parameters: json.RawMessage("{}")}, executor), ErrToolRegistryFrozen)
	requireKind(t, registry.Register(ToolDefinition{Name: "other", Parameters: json.RawMessage("{}")}, executor), nil)
	defs := snapshot.Definitions()
	defs[0].Parameters[0] = '!'
	if len(defs) != 2 || defs[0].Name != "z" || snapshot.Definitions()[0].Parameters[0] != '{' {
		t.Fatal("mutable or unordered definitions")
	}
	for _, metadata := range []map[string]json.RawMessage{{"": json.RawMessage("1")}, {"x": json.RawMessage("{")}} {
		_, err := scope.StartRun(t.Context(), RunOptions{Metadata: metadata})
		requireKind(t, err, ErrInvalidConfig)
	}
	opts := RunOptions{Metadata: map[string]json.RawMessage{"k": json.RawMessage("1")}}
	run, err := scope.StartRun(t.Context(), opts)
	requireKind(t, err, nil)
	opts.Metadata["k"][0] = '2'
	if string(run.options.Metadata["k"]) != "1" || run.ID() == "" {
		t.Fatal("invalid metadata or id")
	}
	requireKind(t, scope.Close(), ErrScopeHasActiveRuns)
	for _, invalid := range []RunOutcome{{}, {Status: RunStatusFailed}, {Status: RunStatusSucceeded, Error: &RunError{}}, {Status: RunStatusCancelled, Error: &RunError{Code: "x"}}} {
		requireKind(t, run.Finish(t.Context(), invalid), ErrInvalidConfig)
	}
	requireKind(t, run.Finish(t.Context(), RunOutcome{Status: RunStatusFailed, Error: &RunError{Code: "x", Message: "failed"}}), nil)
	requireKind(t, run.Finish(t.Context(), success), ErrRunNotOpen)
	requireKind(t, scope.Close(), nil)
	requireKind(t, scope.Close(), nil)
	_, err = scope.StartRun(t.Context(), RunOptions{})
	requireKind(t, err, ErrScopeClosed)
}

func TestConcurrentRunLifecycle(t *testing.T) {
	scope, err := NewScope(ScopeConfig{Mode: ModeLive})
	requireKind(t, err, nil)
	var wg sync.WaitGroup
	runs := make(chan *Run, 64)
	for range cap(runs) {
		wg.Go(func() {
			run, err := scope.StartRun(t.Context(), RunOptions{})
			if err != nil {
				t.Error(err)
				return
			}
			runs <- run
		})
	}
	wg.Wait()
	close(runs)
	requireKind(t, scope.Close(), ErrScopeHasActiveRuns)
	ids := map[string]bool{}
	for run := range runs {
		if ids[run.ID()] {
			t.Fatal("duplicate id")
		}
		ids[run.ID()] = true
		wg.Go(func() {
			if err := run.Finish(t.Context(), success); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	requireKind(t, scope.Close(), nil)
}

func TestStartCloseAndBeginFinishRaces(t *testing.T) {
	for range 100 {
		scope, _ := NewScope(ScopeConfig{Mode: ModeLive})
		closed := make(chan error, 1)
		go func() { closed <- scope.Close() }()
		run, err := scope.StartRun(t.Context(), RunOptions{})
		if err != nil {
			requireKind(t, err, ErrScopeClosed)
			requireKind(t, <-closed, nil)
			continue
		}
		requireKind(t, <-closed, ErrScopeHasActiveRuns)
		requireKind(t, run.Finish(t.Context(), success), nil)
		requireKind(t, scope.Close(), nil)
	}
	for range 100 {
		scope, _ := NewScope(ScopeConfig{Mode: ModeLive})
		run, _ := scope.StartRun(t.Context(), RunOptions{})
		done := make(chan error, 1)
		go func() { done <- run.Finish(t.Context(), success) }()
		op, err := run.beginOperation(t.Context(), ExecutionEvent{Kind: "started"})
		if err != nil {
			requireKind(t, err, ErrRunNotOpen)
			requireKind(t, <-done, nil)
		} else {
			requireKind(t, <-done, ErrRunHasActiveOperations)
			requireKind(t, op.finish(ExecutionEvent{Kind: "finished"}, nil), nil)
			requireKind(t, run.Finish(t.Context(), success), nil)
		}
		requireKind(t, scope.Close(), nil)
	}
}

func TestOperationCommitOrder(t *testing.T) {
	var events []ExecutionEvent
	scope, run := startTestRun(t, t.Context(), func(_ context.Context, e ExecutionEvent) error {
		events = append(events, e)
		return nil
	})
	var wg sync.WaitGroup
	for range 80 {
		wg.Go(func() {
			op, err := run.beginOperation(t.Context(), ExecutionEvent{Kind: "started"})
			if err != nil {
				t.Error(err)
				return
			}
			if err := op.finish(ExecutionEvent{Kind: "finished"}, nil); err != nil {
				t.Error(err)
			}
			if err := op.finish(ExecutionEvent{Kind: "finished"}, nil); !errors.Is(err, errOperationClosed) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	requireKind(t, run.Finish(t.Context(), success), nil)
	requireKind(t, scope.Close(), nil)
	if len(events) != 162 || events[0].Kind != EventRunStarted || events[161].Kind != EventRunFinished {
		t.Fatal(len(events))
	}
	var outcome RunOutcome
	requireKind(t, json.Unmarshal(events[161].Payload, &outcome), nil)
	if outcome != success {
		t.Fatal(outcome)
	}
	seen := map[string]bool{}
	calls := map[string]string{}
	for i, e := range events {
		if e.Sequence != uint64(i+1) || e.EventID == "" || seen[e.EventID] || e.RunID != run.ID() {
			t.Fatal(e)
		}
		seen[e.EventID] = true
		if e.CallID != "" {
			if e.Kind == "finished" && calls[e.CallID] != "started" {
				t.Fatal(e)
			}
			calls[e.CallID] = e.Kind
		}
	}
	if len(calls) != 80 {
		t.Fatal("operation identity")
	}
}

func TestOperationCleanup(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	failure := errors.New("write failure")
	entered, release := make(chan struct{}), make(chan struct{})
	scope, run := startTestRun(t, parent, func(ctx context.Context, e ExecutionEvent) error {
		if e.Kind == "finished" {
			if _, ok := ctx.Deadline(); ctx.Err() != nil || !ok {
				t.Error("invalid cleanup context")
			}
			close(entered)
			<-release
			return failure
		}
		return nil
	})
	op, err := run.beginOperation(t.Context(), ExecutionEvent{Kind: "started"})
	requireKind(t, err, nil)
	cancel()
	select {
	case <-op.ctx.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation lost")
	}
	done := make(chan error, 1)
	go func() { done <- op.finish(ExecutionEvent{Kind: "finished"}, op.ctx.Err()) }()
	<-entered
	requireKind(t, run.Finish(t.Context(), success), ErrRunHasActiveOperations)
	requireKind(t, scope.Close(), ErrScopeHasActiveRuns)
	close(release)
	err = <-done
	for _, kind := range []error{failure, context.Canceled, ErrRecording} {
		requireKind(t, err, kind)
	}
	requireKind(t, run.Finish(t.Context(), RunOutcome{Status: RunStatusCancelled}), nil)
	requireKind(t, scope.Close(), nil)
}

func TestCommitConfirmation(t *testing.T) {
	failure := errors.New("not committed")
	for _, tc := range []struct {
		name    string
		results []error
		last    uint64
		blocked bool
	}{
		{"confirmed", []error{nil}, 1, false},
		{"rejected", []error{failure}, 0, false},
		{"retry", []error{ErrCommitUnknown, nil}, 1, false},
		{"absent", []error{ErrCommitUnknown, failure}, 0, false},
		{"unknown", []error{ErrCommitUnknown, ErrCommitUnknown}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts []ExecutionEvent
			c := eventCommitter{runID: "test", recorder: testWriter(func(_ context.Context, e ExecutionEvent) error {
				attempts = append(attempts, e)
				if len(attempts) > len(tc.results) {
					return nil
				}
				return tc.results[len(attempts)-1]
			})}
			commit := func() error { return c.commit(t.Context(), ExecutionEvent{Kind: "test"}, FailureStageStartedRecording) }
			requireKind(t, commit(), tc.results[len(tc.results)-1])
			if c.lastSequence != tc.last || len(attempts) != len(tc.results) {
				t.Fatal(attempts)
			}
			if len(attempts) == 2 && !reflect.DeepEqual(attempts[0], attempts[1]) {
				t.Fatal("retry changed event")
			}
			if tc.blocked {
				requireKind(t, commit(), ErrCommitUnknown)
				if len(attempts) != 2 {
					t.Fatal("continued after uncertain write")
				}
			} else {
				requireKind(t, commit(), nil)
				if attempts[len(attempts)-1].Sequence != tc.last+1 {
					t.Fatal(attempts)
				}
			}
		})
	}
}

func TestFinishFailureAndStartFailure(t *testing.T) {
	for _, kind := range []string{EventRunStarted, "started", EventRunFinished} {
		t.Run(kind, func(t *testing.T) {
			scope, err := NewScope(ScopeConfig{Mode: ModeRecord, Recorder: testWriter(func(_ context.Context, e ExecutionEvent) error {
				if e.Kind == kind {
					return errors.New("failed")
				}
				return nil
			})})
			requireKind(t, err, nil)
			run, err := scope.StartRun(t.Context(), RunOptions{})
			if kind == EventRunStarted {
				requireKind(t, err, ErrRecording)
			} else {
				requireKind(t, err, nil)
				if kind == "started" {
					_, err = run.beginOperation(t.Context(), ExecutionEvent{Kind: kind})
					requireKind(t, err, ErrRecording)
					requireKind(t, run.Finish(t.Context(), success), nil)
				} else {
					requireKind(t, run.Finish(t.Context(), success), ErrRecording)
					if run.state != runFinishFailed {
						t.Fatal(run.state)
					}
					requireKind(t, run.Finish(t.Context(), success), ErrRunNotOpen)
				}
			}
			requireKind(t, scope.Close(), nil)
		})
	}
}
