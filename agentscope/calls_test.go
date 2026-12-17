package agentscope

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

type blockedStream struct {
	entered, done chan struct{}
	closes        atomic.Int32
}

func (s *blockedStream) Close() error {
	if s.closes.Add(1) == 1 {
		close(s.done)
	}
	return nil
}
func (s *blockedStream) Recv() (Chunk, error) { close(s.entered); <-s.done; return Chunk{}, io.EOF }

func TestStreamInterrupt(t *testing.T) {
	for _, cause := range []error{context.Canceled, ErrModelStreamClosed} {
		t.Run(cause.Error(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var ends atomic.Int32
			scope, r := startTestRun(t, t.Context(), func(ctx context.Context, e ExecutionEvent) error {
				if e.Kind == EventModelCallFinished {
					ends.Add(1)
					return ctx.Err()
				}
				return nil
			})
			src := &blockedStream{entered: make(chan struct{}), done: make(chan struct{})}
			st, _, err := r.StreamModelCall(ctx, ModelRequest{}, StreamingModelFunc(func(context.Context, ModelRequest) (ModelStream, error) { return src, nil }), ModelCallOptions{"a"})
			requireKind(t, err, nil)
			res := make(chan error, 1)
			go func() { _, err := st.Recv(); res <- err }()
			<-src.entered
			_, err = st.Recv()
			requireKind(t, err, ErrConcurrentStreamRecv)
			requireKind(t, r.Finish(ctx, success), ErrRunHasActiveOperations)
			if cause == context.Canceled {
				cancel()
			} else {
				requireKind(t, st.Close(), nil)
			}
			select {
			case err = <-res:
				requireKind(t, err, cause)
			case <-time.After(5 * time.Second):
				t.Fatal("Recv did not return")
			}
			requireKind(t, st.Close(), nil)
			_, err = st.Result()
			requireKind(t, err, cause)
			if src.closes.Load() != 1 || ends.Load() != 1 {
				t.Fatal("duplicate cleanup")
			}
			requireKind(t, r.Finish(ctx, success), nil)
			requireKind(t, scope.Close(), nil)
		})
	}
}

type eventSource []ExecutionEvent

func (s eventSource) Snapshot(context.Context, string) ([]ExecutionEvent, error) { return s, nil }
func replayTestRun(t *testing.T, events eventSource) *Run {
	t.Helper()
	s, err := NewScope(ScopeConfig{Mode: ModeReplay, SnapshotReader: events})
	requireKind(t, err, nil)
	r, err := s.StartRun(t.Context(), RunOptions{ReplaySourceRunID: events[0].RunID})
	requireKind(t, err, nil)
	return r
}

type endlessStream struct{}

func (endlessStream) Recv() (Chunk, error) { return Chunk{Delta: ChunkDelta{Content: "x"}}, nil }
func (endlessStream) Close() error         { return nil }

func TestCallRecordingBoundaries(t *testing.T) {
	ctx := t.Context()
	for _, kind := range []string{EventModelCallStarted, EventModelCallFinished, EventModelStreamChunk, EventToolCallStarted, EventToolCallFinished} {
		t.Run(kind, func(t *testing.T) {
			var events eventSource
			failed := false
			_, r := startTestRun(t, ctx, func(_ context.Context, e ExecutionEvent) error {
				if !failed && e.Kind == kind {
					failed = true
					return io.ErrShortWrite
				}
				events = append(events, e)
				return nil
			})
			calls := 0
			invoke := func() error {
				switch kind {
				case EventToolCallStarted, EventToolCallFinished:
					_, err := r.ExecuteToolDirect(ctx, "t", ToolCallRequest{"f", []byte("{}")}, ToolExecutorFunc(func(context.Context, ToolCallRequest) (ToolResult, error) { calls++; return ToolResult{}, nil }))
					return err
				case EventModelStreamChunk:
					st, _, err := r.StreamModelCall(ctx, ModelRequest{}, StreamingModelFunc(func(context.Context, ModelRequest) (ModelStream, error) { calls++; return endlessStream{}, nil }), ModelCallOptions{"stream"})
					requireKind(t, err, nil)
					c, err := st.Recv()
					if c.Delta.Content != "" {
						t.Fatal("unrecorded chunk delivered")
					}
					return err
				default:
					_, ref, err := r.ModelCall(ctx, ModelRequest{}, ModelExecutorFunc(func(context.Context, ModelRequest) (ModelResponse, error) { calls++; return ModelResponse{}, nil }), ModelCallOptions{"m"})
					if err != nil && ref.ID() != "" {
						t.Fatal("failed reference")
					}
					return err
				}
			}
			requireKind(t, invoke(), ErrRecording)
			switch kind {
			case EventModelCallStarted, EventToolCallStarted:
				if calls != 0 {
					t.Fatal("executed before Started")
				}
				requireKind(t, invoke(), nil)
			case EventModelCallFinished:
				requireKind(t, invoke(), ErrModelInvocationAlreadyUsed)
			case EventToolCallFinished:
				requireKind(t, invoke(), ErrToolInvocationAlreadyUsed)
			}
			if calls != 1 {
				t.Fatal(calls)
			}
			requireKind(t, r.Finish(ctx, success), nil)
			if kind == EventModelStreamChunk {
				replay := replayTestRun(t, events)
				st, _, err := replay.StreamModelCall(ctx, ModelRequest{}, nil, ModelCallOptions{"stream"})
				requireKind(t, err, nil)
				_, err = st.Recv()
				requireKind(t, err, ErrRecording)
			}
		})
	}
}

func TestReplayIndexIntegrity(t *testing.T) {
	ctx := t.Context()
	var events eventSource
	_, r := startTestRun(t, ctx, func(_ context.Context, e ExecutionEvent) error { events = append(events, e); return nil })
	for _, key := range []ModelInvocationKey{"a", "b"} {
		_, _, err := r.ModelCall(ctx, ModelRequest{}, ModelExecutorFunc(func(context.Context, ModelRequest) (ModelResponse, error) { return ModelResponse{}, nil }), ModelCallOptions{key})
		requireKind(t, err, nil)
	}
	requireKind(t, r.Finish(ctx, success), nil)
	for _, change := range []func(eventSource){
		func(e eventSource) { e[2].CallID = "orphan" },
		func(e eventSource) { e[3].CallID = e[1].CallID },
		func(e eventSource) { e[4].CallID = e[1].CallID },
		func(e eventSource) { e[1].Payload = append(slices.Clone(e[1].Payload), ' ') },
		func(e eventSource) { e[1].Sequence++ },
	} {
		bad := slices.Clone(events)
		change(bad)
		requireKind(t, ValidateEvents(r.ID(), bad), ErrReplayIntegrity)
	}
	bad := slices.Clone(events)
	bad[3].Payload = bad[1].Payload
	requireKind(t, ValidateEvents(r.ID(), bad), ErrReplayAmbiguous)
	incomplete := slices.Delete(slices.Clone(events), 2, 3)
	for i := range incomplete {
		incomplete[i].Sequence = uint64(i + 1)
	}
	rep := replayTestRun(t, incomplete)
	for range 2 {
		_, _, err := rep.ModelCall(ctx, ModelRequest{}, nil, ModelCallOptions{"a"})
		requireKind(t, err, ErrRecordingIntegrity)
	}
	_, _, err := rep.ModelCall(ctx, ModelRequest{}, nil, ModelCallOptions{"b"})
	requireKind(t, err, nil)
	_, _, err = rep.ModelCall(ctx, ModelRequest{}, nil, ModelCallOptions{"b"})
	requireKind(t, err, ErrReplayAlreadyConsumed)
}

func TestToolContracts(t *testing.T) {
	ctx := t.Context()
	reg := NewToolRegistry()
	fn := ToolExecutorFunc(func(context.Context, ToolCallRequest) (ToolResult, error) { return ToolResult{}, nil })
	d := ToolDefinition{Name: "z", Parameters: []byte("{}")}
	requireKind(t, reg.Register(d, fn), nil)
	requireKind(t, reg.Register(d, fn), ErrToolAlreadyRegistered)
	s, err := NewScope(ScopeConfig{Mode: ModeLive, ToolRegistry: reg})
	requireKind(t, err, nil)
	d.Name = "a"
	requireKind(t, reg.Register(d, fn), nil)
	requireKind(t, s.ToolRegistry().Register(d, fn), ErrToolRegistryFrozen)
	d.Parameters[0] = 'x'
	defs := reg.Definitions()
	defs[0].Parameters[0] = 'x'
	if len(s.ToolRegistry().Definitions()) != 1 || reg.Definitions()[0].Name != "z" || string(reg.Definitions()[0].Parameters) != "{}" {
		t.Fatal("mutable registry")
	}
	_, err = reg.Execute(ctx, ToolCallRequest{"a", []byte("[]")})
	requireKind(t, err, ErrInvalidToolCall)
	res, err := reg.Execute(ctx, ToolCallRequest{"a", []byte("{}")})
	if err != nil || string(res.Output) != "null" {
		t.Fatal(res, err)
	}
	for _, bad := range []ToolResult{{Output: []byte("[")}, {Error: &ToolError{}}, {Output: []byte("1"), Error: &ToolError{"x", "y"}}} {
		_, err = normalizeTool(bad, nil)
		requireKind(t, err, ErrInvalidToolResult)
	}
}

func TestExecutionErrors(t *testing.T) {
	ctx := t.Context()
	var events eventSource
	_, r := startTestRun(t, ctx, func(_ context.Context, e ExecutionEvent) error { events = append(events, e); return nil })
	for i := range 2 {
		if i == 1 {
			r = replayTestRun(t, events)
		}
		_, _, err := r.ModelCall(ctx, ModelRequest{}, ModelExecutorFunc(func(context.Context, ModelRequest) (ModelResponse, error) {
			return ModelResponse{}, context.DeadlineExceeded
		}), ModelCallOptions{"m"})
		requireKind(t, err, context.DeadlineExceeded)
		req := ToolCallRequest{"f", []byte("{}")}
		_, err = r.ExecuteToolDirect(ctx, "failed", req, ToolExecutorFunc(func(context.Context, ToolCallRequest) (ToolResult, error) { return ToolResult{}, errors.New("failed") }))
		if err == nil {
			t.Fatal("expected tool failure")
		}
		v, err := r.ExecuteToolDirect(ctx, "business", req, ToolExecutorFunc(func(context.Context, ToolCallRequest) (ToolResult, error) {
			return ToolResult{Error: &ToolError{"missing", "key missing"}}, nil
		}))
		if err != nil || v.Result.Error == nil || v.Result.Error.Code != "missing" {
			t.Fatal(v, err)
		}
		requireKind(t, r.Finish(ctx, success), nil)
	}
}

func TestAssemblerAtomic(t *testing.T) {
	for _, delta := range []ToolCallDelta{{ID: "other"}, {Name: "other"}, {Index: -1}} {
		a := assembler{}
		requireKind(t, a.apply(Chunk{Delta: ChunkDelta{Content: "a", ToolCalls: []ToolCallDelta{{ID: "id", Name: "f", ArgumentsDelta: "{"}}}}), nil)
		requireKind(t, a.apply(Chunk{Delta: ChunkDelta{Content: "b", ToolCalls: []ToolCallDelta{{ArgumentsDelta: "}"}, delta}}}), ErrModelProtocol)
		prefix := a.partial()
		if prefix.Delta.Content != "a" || prefix.Delta.ToolCalls[0].ArgumentsDelta != "{" || a.state != assemblyFailed {
			t.Fatal("invalid chunk changed prefix")
		}
		prefix.Delta.ToolCalls[0].ID = "changed"
		if a.partial().Delta.ToolCalls[0].ID != "id" {
			t.Fatal("mutable partial")
		}
	}
}

func TestAssemblerAfterFinishReason(t *testing.T) {
	reason := FinishReasonStop
	usage := Usage{TotalTokens: 3}
	finish := Chunk{Delta: ChunkDelta{Content: "final"}, FinishReason: &reason}

	for _, tc := range []struct {
		name   string
		chunks []Chunk
	}{
		{name: "EOF"},
		{name: "empty chunks and trailing usage", chunks: []Chunk{{}, {Usage: &usage}, {Delta: ChunkDelta{ToolCalls: []ToolCallDelta{}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a assembler
			requireKind(t, a.apply(finish), nil)
			for _, chunk := range tc.chunks {
				requireKind(t, a.apply(chunk), nil)
			}
			response, err := a.complete()
			requireKind(t, err, nil)
			if response.Message.Content != "final" || response.FinishReason != reason {
				t.Fatalf("unexpected response: %+v", response)
			}
			if len(tc.chunks) == 0 {
				if response.Usage != nil {
					t.Fatalf("unexpected usage: %+v", response.Usage)
				}
			} else if response.Usage == nil || *response.Usage != usage {
				t.Fatalf("unexpected usage: %+v", response.Usage)
			}
		})
	}

	for _, tc := range []struct {
		name       string
		chunk      Chunk
		priorUsage bool
	}{
		{name: "content", chunk: Chunk{Delta: ChunkDelta{Content: "late"}}},
		{name: "tool delta with usage", chunk: Chunk{Delta: ChunkDelta{ToolCalls: []ToolCallDelta{{Index: 0, ArgumentsDelta: "{}"}}}, Usage: &usage}},
		{name: "repeated finish reason", chunk: Chunk{FinishReason: &reason}},
		{name: "duplicate usage", chunk: Chunk{Usage: &usage}, priorUsage: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a assembler
			requireKind(t, a.apply(finish), nil)
			if tc.priorUsage {
				requireKind(t, a.apply(Chunk{Usage: &usage}), nil)
			}
			requireKind(t, a.apply(tc.chunk), ErrModelProtocol)
			prefix := a.partial()
			if prefix.Delta.Content != "final" || len(prefix.Delta.ToolCalls) != 0 || (prefix.Usage != nil) != tc.priorUsage {
				t.Fatalf("invalid chunk changed prefix: %+v", prefix)
			}
			_, err := a.complete()
			requireKind(t, err, ErrModelProtocol)
		})
	}
}
