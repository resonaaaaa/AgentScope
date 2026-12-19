package research

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

var injected = errors.New("injected failure")

// Recording preserves the Go error chain. Replay restores the SDK's semantic code.
func TestToolFailureReplay(t *testing.T) {
	p := new(provider)
	var calls atomic.Int32
	a := agent(t, p, func(_ context.Context, name string) error {
		calls.Add(1)
		if name == "calculate" {
			return errors.Join(injected, context.DeadlineExceeded)
		}
		return nil
	})
	store := new(recording.InMemoryRecorder).SDK()
	record, err := a.Run(t.Context(), as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "", Question, nil)
	if !errors.Is(err, injected) || !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 4 || p.calls.Load() != 2 {
		t.Fatal(record, err)
	}
	replay, err := a.Run(t.Context(), as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: store}, record.RunID, Question, nil)
	if !errors.Is(err, context.DeadlineExceeded) || record.Status != as.RunStatusCancelled || replay.Status != record.Status || calls.Load() != 4 || p.calls.Load() != 2 {
		t.Fatal(replay, err)
	}
}

type reject struct {
	kind string
	as.Recorder
}

func (r reject) Append(ctx context.Context, e as.ExecutionEvent) error {
	if r.kind == e.Kind {
		return injected
	}
	return r.Recorder.Append(ctx, e)
}
func TestRecorderStopsGraph(t *testing.T) {
	for _, tc := range []struct {
		kind          string
		models, tools int32
	}{
		{as.EventModelCallStarted, 0, 0}, {as.EventModelStreamChunk, 1, 0}, {as.EventToolCallStarted, 1, 0}, {as.EventToolCallFinished, 1, 3}, {as.EventRunFinished, 3, 4},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			p := new(provider)
			var tools atomic.Int32
			a := agent(t, p, func(context.Context, string) error { tools.Add(1); return nil })
			store := new(recording.InMemoryRecorder).SDK()
			result, err := a.Run(t.Context(), as.ScopeConfig{Mode: as.ModeRecord, Recorder: reject{tc.kind, store}}, "", Question, nil)
			if !errors.Is(err, as.ErrRecording) || errors.Is(err, as.ErrScopeHasActiveRuns) || p.calls.Load() != tc.models || tools.Load() != tc.tools || result.Status == as.RunStatusSucceeded {
				t.Fatal(result, err, p.calls.Load(), tools.Load())
			}
			events, err := store.Snapshot(t.Context(), result.RunID)
			must(t, err)
			counts := map[string]int{}
			for _, event := range events {
				counts[event.Kind]++
			}
			if counts[tc.kind] != 0 || counts[as.EventToolCallStarted] != int(tc.tools) {
				t.Fatal("unexpected committed prefix", counts)
			}
			if tc.kind == as.EventRunFinished {
				if result.Status != "" || counts[as.EventToolCallFinished] != 4 || counts[as.EventModelCallFinished] != 3 {
					t.Fatal("graph succeeded but final commit failed", result, counts)
				}
				return
			}
			assertOutcome(t, events, as.RunStatusFailed)
		})
	}
}
func TestExecutionFailures(t *testing.T) {
	for _, failure := range []string{"open", "read", "invalid", "parallel"} {
		t.Run(failure, func(t *testing.T) {
			var tools atomic.Int32
			p := new(provider)
			if failure != "parallel" {
				p.stream = func(context.Context, []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
					if failure == "open" {
						return nil, injected
					}
					reader, w := schema.Pipe[*schema.Message](2)
					defer w.Close()
					w.Send(schema.AssistantMessage("prefix", nil), nil)
					if failure == "read" {
						w.Send(nil, injected)
					} else {
						i := 0
						w.Send(schema.AssistantMessage("", []schema.ToolCall{{Index: &i, ID: "bad", Function: schema.FunctionCall{Name: "search_language", Arguments: "{"}}}), nil)
					}
					return reader, nil
				}
			}
			a := agent(t, p, func(_ context.Context, name string) error {
				tools.Add(1)
				if name == "search_language" {
					return injected
				}
				return nil
			})
			store := new(recording.InMemoryRecorder).SDK()
			var log bytes.Buffer
			result, err := a.Run(t.Context(), as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "", Question, &log)
			want := injected
			if failure == "invalid" {
				want = as.ErrModelProtocol
			}
			if !errors.Is(err, want) || p.calls.Load() != 1 {
				t.Fatal(err)
			}
			events, err := store.Snapshot(t.Context(), result.RunID)
			must(t, err)
			assertOutcome(t, events, as.RunStatusFailed)
			if failure == "parallel" {
				success, failed := 0, 0
				for _, e := range events {
					if e.Kind == as.EventToolCallFinished {
						if bytes.Contains(e.Payload, []byte(`"Result":null`)) {
							failed++
						} else {
							success++
						}
					}
				}
				if tools.Load() != 3 || success != 2 || failed != 1 {
					t.Fatal(tools.Load(), success, failed)
				}
			} else if tools.Load() != 0 {
				t.Fatal("tools invoked after model failure")
			}
			if failure == "read" && (!bytes.Contains(log.Bytes(), []byte("prefix")) || events[2].Kind != as.EventModelStreamChunk) {
				t.Fatal(log.String())
			}
		})
	}
}

func TestCancellationDrainsOperations(t *testing.T) {
	for _, phase := range []string{"provider", "parallel", "calculator"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered := make(chan struct{}, 3)
			exited := make(chan struct{}, 3)
			block := func(ctx context.Context) error {
				defer func() { exited <- struct{}{} }()
				entered <- struct{}{}
				<-ctx.Done()
				return ctx.Err()
			}
			p := new(provider)
			if phase == "provider" {
				p.stream = func(ctx context.Context, _ []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
					reader, w := schema.Pipe[*schema.Message](0)
					go func() { defer w.Close(); block(ctx) }()
					return reader, nil
				}
			}
			a := agent(t, p, func(ctx context.Context, name string) error {
				if phase == "parallel" || name == "calculate" {
					return block(ctx)
				}
				return nil
			})
			store := new(recording.InMemoryRecorder).SDK()
			done := make(chan struct{})
			var result Result
			var err error
			go func() {
				defer close(done)
				result, err = a.Run(ctx, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "", Question, nil)
			}()
			n := 1
			if phase == "parallel" {
				n = 3
			}
			for range n {
				select {
				case <-entered:
				case <-time.After(3 * time.Second):
					t.Fatal("not blocked")
				}
			}
			cancel()
			select {
			case <-done:
			case <-time.After(7 * time.Second):
				t.Fatal("operations did not drain")
			}
			for range n {
				select {
				case <-exited:
				case <-time.After(time.Second):
					t.Fatal("blocked execution did not exit")
				}
			}
			if !errors.Is(err, context.Canceled) || errors.Is(err, as.ErrScopeHasActiveRuns) || result.Status != as.RunStatusCancelled {
				t.Fatal(result, err)
			}
			events, err := store.Snapshot(t.Context(), result.RunID)
			must(t, err)
			assertOutcome(t, events, as.RunStatusCancelled)
		})
	}
}

func TestGraphBounds(t *testing.T) {
	for _, tc := range []string{"deadline", "loop"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			if tc == "deadline" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 250*time.Millisecond)
				defer cancel()
			}
			p := &provider{stream: func(ctx context.Context, _ []*schema.Message) (*schema.StreamReader[*schema.Message], error) {
				if tc == "deadline" {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				// Always ask for tools again, even after receiving results.
				return Mock{}.Stream(ctx, nil)
			}}
			a := agent(t, p, func(context.Context, string) error { return nil })
			store := new(recording.InMemoryRecorder).SDK()
			result, err := a.Run(ctx, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "", Question, nil)
			if err == nil || errors.Is(err, as.ErrScopeHasActiveRuns) {
				t.Fatal(err)
			}
			want := as.RunStatusFailed
			if tc == "deadline" {
				want = as.RunStatusCancelled
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(err)
				}
			} else if p.calls.Load() != 6 {
				t.Fatal(p.calls.Load(), err)
			}
			events, err := store.Snapshot(t.Context(), result.RunID)
			must(t, err)
			assertOutcome(t, events, want)
		})
	}
}
