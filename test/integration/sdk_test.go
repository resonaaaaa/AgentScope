package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type sdkStream struct {
	chunks  []as.Chunk
	failure error
}

func (s *sdkStream) Close() error { return nil }
func (s *sdkStream) Recv() (as.Chunk, error) {
	if len(s.chunks) == 0 {
		return as.Chunk{}, s.failure
	}
	c := s.chunks[0]
	s.chunks = s.chunks[1:]
	return c, nil
}
func sdkRun(t *testing.T, c as.ScopeConfig, source string) (*as.Scope, *as.Run) {
	t.Helper()
	s, err := as.NewScope(c)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.StartRun(t.Context(), as.RunOptions{ReplaySourceRunID: source, Metadata: map[string]json.RawMessage{"version": []byte("2")}})
	if err != nil {
		t.Fatal(err)
	}
	return s, r
}
func finishSDK(t *testing.T, s *as.Scope, r *as.Run) {
	t.Helper()
	if err := r.Finish(t.Context(), as.RunOutcome{Status: as.RunStatusSucceeded}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

type sdkTool struct{ calls atomic.Int32 }

func (e *sdkTool) Execute(context.Context, as.ToolCallRequest) (as.ToolResult, error) {
	e.calls.Add(1)
	return as.ToolResult{Output: []byte("42")}, nil
}

func TestSDKAgent(t *testing.T) {
	ctx := t.Context()
	tool := new(sdkTool)
	registry := as.NewToolRegistry()
	if err := registry.Register(as.ToolDefinition{Name: "calc", Parameters: []byte("{}")}, tool); err != nil {
		t.Fatal(err)
	}
	var real atomic.Int32
	agent := func(s *as.Scope, r *as.Run) {
		model := as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
			real.Add(1)
			return as.ModelResponse{Message: as.Message{Role: as.RoleAssistant, ToolCalls: []as.ToolCall{{Name: "calc", ID: "id", Arguments: []byte(`{ "op":"<" }`)}}}}, nil
		})
		resp, ref, err := r.ModelCall(ctx, as.ModelRequest{Tools: s.ToolRegistry().Definitions()}, model, as.ModelCallOptions{InvocationKey: "plan"})
		if err != nil {
			t.Fatal(err)
		}
		call := resp.Message.ToolCalls[0]
		bad := call
		bad.Arguments = []byte(`{"op":"<"}`)
		if _, err = r.ExecuteTool(ctx, ref, bad, tool); !errors.Is(err, as.ErrToolCallMismatch) {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var ok atomic.Int32
		for range 8 {
			wg.Go(func() {
				got, err := r.ExecuteTool(ctx, ref, call, s.ToolRegistry())
				if err == nil && string(got.Result.Output) == "42" {
					ok.Add(1)
				} else if !errors.Is(err, as.ErrToolInvocationAlreadyUsed) && !errors.Is(err, as.ErrReplayAlreadyConsumed) {
					t.Errorf("tool: %v", err)
				}
			})
		}
		wg.Wait()
		if ok.Load() != 1 {
			t.Fatal(ok.Load())
		}
		direct, err := r.ExecuteToolDirect(ctx, "direct", as.ToolCallRequest{Name: "calc", Arguments: []byte("{}")}, tool)
		if err != nil || string(direct.Result.Output) != "42" {
			t.Fatal(direct, err)
		}
		finishSDK(t, s, r)
	}
	store := new(recording.InMemoryRecorder).SDK()
	s, r := sdkRun(t, as.ScopeConfig{Mode: as.ModeLive, ToolRegistry: registry}, "")
	agent(s, r)
	s, r = sdkRun(t, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store, ToolRegistry: registry}, "")
	agent(s, r)
	events, err := store.Snapshot(ctx, r.ID())
	if err != nil || len(events) != 8 {
		t.Fatal(len(events), err)
	}
	var buf bytes.Buffer
	if err = snapshotfile.WriteSDKSnapshot(&buf, events); err != nil {
		t.Fatal(err)
	}
	if err = snapshotfile.WriteSDKSnapshot(io.Discard, events, "calc"); !errors.Is(err, snapshotfile.ErrCredentials) {
		t.Fatal(err)
	}
	snapshot, err := snapshotfile.LoadSDKSnapshot(ctx, bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = snapshotfile.LoadSDKSnapshot(ctx, bytes.NewReader(bytes.Replace(buf.Bytes(), []byte("2.0.0"), []byte("1.0.0"), 1))); err == nil {
		t.Fatal("wrong version accepted")
	}
	agent(sdkRun(t, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: snapshot, ToolRegistry: registry}, r.ID()))
	if real.Load() != 2 || tool.calls.Load() != 4 {
		t.Fatal("replayed side effect")
	}
}

func TestSDKInterleaved(t *testing.T) {
	ctx := t.Context()
	store := new(recording.InMemoryRecorder).SDK()
	s, r := sdkRun(t, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "")
	id := r.ID()
	reason := as.FinishReasonStop
	stream := as.StreamingModelFunc(func(context.Context, as.ModelRequest) (as.ModelStream, error) {
		return &sdkStream{[]as.Chunk{
			{Delta: as.ChunkDelta{Content: "a", ToolCalls: []as.ToolCallDelta{{Index: 1, Name: "g", ID: "y", ArgumentsDelta: "{"}}}},
			{},
			{Delta: as.ChunkDelta{Content: "b", ToolCalls: []as.ToolCallDelta{{Index: 0, Name: "f", ID: "x", ArgumentsDelta: "{}"}, {Index: 1, ArgumentsDelta: "}"}}}, FinishReason: &reason},
			{Usage: &as.Usage{TotalTokens: 9}},
		}, io.EOF}, nil
	})
	for _, mode := range []as.Mode{as.ModeRecord, as.ModeReplay} {
		keys := []string{"first", "second"}
		if mode == as.ModeReplay {
			s, r = sdkRun(t, as.ScopeConfig{Mode: mode, SnapshotReader: store}, id)
			keys = []string{"second", "first"}
			_, _, err := r.ModelCall(ctx, as.ModelRequest{Model: "wrong"}, nil, as.ModelCallOptions{InvocationKey: "first"})
			if !errors.Is(err, as.ErrReplayMismatch) {
				t.Fatal(err)
			}
			stream = nil
		}
		var streams []*as.ModelCallStream
		for _, k := range keys {
			st, _, err := r.StreamModelCall(ctx, as.ModelRequest{}, stream, as.ModelCallOptions{InvocationKey: as.ModelInvocationKey(k + "-stream")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = st.Result(); !errors.Is(err, as.ErrModelCallNotComplete) {
				t.Fatal(err)
			}
			streams = append(streams, st)
		}
		var wg sync.WaitGroup
		entered := make(chan struct{}, 4)
		release := make(chan struct{})
		for i, k := range keys {
			wg.Go(func() {
				var model as.ModelExecutorFunc
				if mode == as.ModeRecord {
					model = func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
						entered <- struct{}{}
						<-release
						return as.ModelResponse{Message: as.Message{Content: k}}, nil
					}
				}
				resp, _, err := r.ModelCall(ctx, as.ModelRequest{}, model, as.ModelCallOptions{InvocationKey: as.ModelInvocationKey(k)})
				if err != nil || resp.Message.Content != k {
					t.Errorf("model %s %v %v", k, resp, err)
				}
			})
			wg.Go(func() {
				_, err := r.ExecuteToolDirect(ctx, as.ToolInvocationKey(k), as.ToolCallRequest{Name: k, Arguments: []byte("{}")}, as.ToolExecutorFunc(func(context.Context, as.ToolCallRequest) (as.ToolResult, error) {
					if mode == as.ModeReplay {
						t.Error("real tool")
					}
					entered <- struct{}{}
					<-release
					return as.ToolResult{}, nil
				}))
				if err != nil {
					t.Error(err)
				}
			})
			wg.Go(func() {
				st := streams[i]
				for j := 0; ; j++ {
					_, err := st.Recv()
					if err == io.EOF && j == 4 {
						break
					}
					if err != nil {
						t.Error(j, err)
						return
					}
				}
				resp, err := st.Result()
				if err != nil || resp.Message.Content != "ab" || len(resp.Message.ToolCalls) != 2 || resp.Message.ToolCalls[1].Name != "g" || resp.Usage.TotalTokens != 9 {
					t.Error(resp, err)
				}
			})
		}
		if mode == as.ModeRecord {
			for range 4 {
				<-entered
			}
		}
		close(release)
		wg.Wait()
		finishSDK(t, s, r)
	}
}

func TestSDKInterruptedStreamExport(t *testing.T) {
	ctx := t.Context()
	store := new(recording.InMemoryRecorder).SDK()
	s, r := sdkRun(t, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "")
	disconnected := errors.New("provider disconnected")
	stream, _, err := r.StreamModelCall(ctx, as.ModelRequest{}, as.StreamingModelFunc(func(context.Context, as.ModelRequest) (as.ModelStream, error) {
		return &sdkStream{chunks: []as.Chunk{
			{Delta: as.ChunkDelta{Content: "text-", ToolCalls: []as.ToolCallDelta{{Index: 0, ID: "x", Name: "f", ArgumentsDelta: `{"q":"tool-`}}}},
			{Delta: as.ChunkDelta{ToolCalls: []as.ToolCallDelta{{Index: 1, ID: "y", Name: "g", ArgumentsDelta: "{}"}}}},
			{Delta: as.ChunkDelta{Content: "value", ToolCalls: []as.ToolCallDelta{{Index: 0, ArgumentsDelta: `value"}`}}}},
		}, failure: disconnected}, nil
	}), as.ModelCallOptions{InvocationKey: "interrupted"})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := stream.Recv(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stream.Recv(); !errors.Is(err, disconnected) {
		t.Fatalf("expected interrupted stream, got %v", err)
	}
	finishSDK(t, s, r)
	events, err := store.Snapshot(ctx, r.ID())
	if err != nil {
		t.Fatal(err)
	}
	if err := snapshotfile.WriteSDKSnapshot(io.Discard, events); err != nil {
		t.Fatal(err)
	}
	for _, credential := range []string{"text-value", "tool-value"} {
		var buf bytes.Buffer
		err := snapshotfile.WriteSDKSnapshot(&buf, events, credential)
		if !errors.Is(err, snapshotfile.ErrCredentials) || buf.Len() != 0 {
			t.Fatalf("split credential: err=%v, wrote %d bytes", err, buf.Len())
		}
	}
}

func TestSDKStreamFailureReplay(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name          string
		chunks        []as.Chunk
		failure, want error
	}{
		{"apply", []as.Chunk{{Delta: as.ChunkDelta{ToolCalls: []as.ToolCallDelta{{Index: -1}}}}}, io.EOF, as.ErrModelProtocol},
		{"complete", []as.Chunk{{Delta: as.ChunkDelta{ToolCalls: []as.ToolCallDelta{{Name: "f", ID: "x", ArgumentsDelta: "["}}}}}, io.EOF, as.ErrModelProtocol},
		{"network", nil, fmt.Errorf("provider disconnected"), nil},
		{"closed", nil, io.EOF, as.ErrModelStreamClosed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := new(recording.InMemoryRecorder).SDK()
			s, r := sdkRun(t, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "")
			id := r.ID()
			for _, mode := range []as.Mode{as.ModeRecord, as.ModeReplay} {
				if mode == as.ModeReplay {
					s, r = sdkRun(t, as.ScopeConfig{Mode: mode, SnapshotReader: store}, id)
				}
				st, _, err := r.StreamModelCall(ctx, as.ModelRequest{}, as.StreamingModelFunc(func(context.Context, as.ModelRequest) (as.ModelStream, error) {
					if mode == as.ModeReplay {
						t.Error("provider invoked")
					}
					return &sdkStream{tc.chunks, tc.failure}, nil
				}), as.ModelCallOptions{InvocationKey: "x"})
				if err != nil {
					t.Fatal(err)
				}
				if tc.name == "closed" && mode == as.ModeRecord {
					st.Close()
				}
				for err == nil {
					_, err = st.Recv()
				}
				if err == io.EOF || errors.Is(err, as.ErrReplayMismatch) || tc.want != nil && !errors.Is(err, tc.want) {
					t.Fatal(err)
				}
				finishSDK(t, s, r)
			}
		})
	}
}
