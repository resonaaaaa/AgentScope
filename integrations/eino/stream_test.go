package eino

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

type streamFunc func(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error)

func (f streamFunc) Stream(ctx context.Context, msg []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return f(ctx, msg, opts...)
}
func (streamFunc) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return nil, errors.New("unexpected Generate")
}

func delta(index int, id, name, args string) schema.ToolCall {
	return schema.ToolCall{Index: &index, Type: "function", ID: id, Function: schema.FunctionCall{Name: name, Arguments: args}}
}

func frames() []*schema.Message {
	return []*schema.Message{
		{Role: schema.Assistant, Content: "a", ToolCalls: []schema.ToolCall{delta(1, "b", "", `{ "x":`)}},
		{},
		{Content: "b", ToolCalls: []schema.ToolCall{delta(0, "a", "first", "{"), delta(1, "", "second", `2 }`)}},
		{ToolCalls: []schema.ToolCall{delta(0, "", "", "}")}, ResponseMeta: &schema.ResponseMeta{FinishReason: "tool_calls"}},
		{ResponseMeta: &schema.ResponseMeta{Usage: &schema.TokenUsage{PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3}}},
	}
}

func TestChunkConversion(t *testing.T) {
	for _, msg := range frames() {
		chunk, err := toAgentScopeChunk(msg)
		must(t, err)
		got, err := toEinoChunk(chunk)
		must(t, err)
		msg.Role = schema.Assistant
		if !reflect.DeepEqual(got, msg) {
			t.Fatalf("got %+v want %+v", got, msg)
		}
	}
	for _, msg := range []*schema.Message{nil, {Role: schema.User}, {ToolCalls: []schema.ToolCall{{}}}, {ToolCalls: []schema.ToolCall{delta(-1, "", "", "")}},
		{ToolCalls: []schema.ToolCall{{Index: ptr(0), Type: "custom"}}}, {ResponseMeta: &schema.ResponseMeta{FinishReason: "invalid"}}, {ResponseMeta: &schema.ResponseMeta{Usage: &schema.TokenUsage{TotalTokens: -1}}}} {
		_, err := toAgentScopeChunk(msg)
		requireError(t, err, ErrConversion)
	}
}

func TestStreamGraphRecordReplay(t *testing.T) {
	var calls atomic.Int32
	provider := streamFunc(func(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
		if calls.Add(1) > 1 {
			return nil, errors.New("replay called provider")
		}
		o := model.GetCommonOptions(nil, opts...)
		if *o.Model != "test" || *o.Temperature != 0 || input[0].Content != "prompt" || input[0].Extra != nil {
			return nil, errors.New("unexpected request")
		}
		return schema.StreamReaderFromArray(frames()), nil
	})
	cfg := Config{Model: "test", Temperature: ptr(0.5), InvocationKeyResolver: func(context.Context, []*schema.Message) (as.ModelInvocationKey, error) { return "stream", nil }}
	adapter, err := NewChatModel(provider, cfg)
	must(t, err)
	g := compose.NewGraph[[]*schema.Message, *schema.Message]()
	must(t, g.AddChatModelNode("chat", adapter))
	must(t, g.AddEdge(compose.START, "chat"))
	must(t, g.AddEdge("chat", compose.END))
	graph, err := g.Compile(t.Context())
	must(t, err)
	store := new(recording.InMemoryRecorder).SDK()
	scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "")
	source := run.ID()
	input := []*schema.Message{{Role: schema.User, Content: "prompt", Extra: map[string]any{modelOriginKey: "stale"}}}
	invoke := func(r *as.Run) (*schema.StreamReader[*schema.Message], error) {
		return graph.Stream(ContextWithRun(t.Context(), r), input, compose.WithChatModelOption(model.WithTemperature(0)))
	}
	reader, err := invoke(run)
	must(t, err)
	defer reader.Close()
	var recorded []*schema.Message
	for _, expected := range frames() {
		msg, err := reader.Recv()
		must(t, err)
		expected.Role = schema.Assistant
		if !reflect.DeepEqual(msg, expected) {
			t.Fatalf("delta: %+v want %+v", msg, expected)
		}
		recorded = append(recorded, msg)
	}
	tail, err := reader.Recv()
	must(t, err)
	ref, ok := ModelCallRefFromMessage(tail)
	if !ok || tail.Content != "" || tail.ResponseMeta != nil || len(tail.ToolCalls) > 0 {
		t.Fatal(tail)
	}
	_, err = reader.Recv()
	requireError(t, err, io.EOF)
	merged, err := schema.ConcatMessages(append(recorded, tail))
	must(t, err)
	if got, ok := ModelCallRefFromMessage(merged); !ok || got != ref || merged.Content != "ab" || len(merged.ToolCalls) != 2 || merged.ToolCalls[1].Function.Arguments != `{ "x":2 }` || merged.ResponseMeta.FinishReason != "tool_calls" || merged.ResponseMeta.Usage.TotalTokens != 3 {
		t.Fatalf("merge: %+v", merged)
	}
	call, err := ToAgentScopeToolCall(merged.ToolCalls[1])
	must(t, err)
	_, err = run.ExecuteTool(t.Context(), ref, call, as.ToolExecutorFunc(func(context.Context, as.ToolCallRequest) (as.ToolResult, error) { return as.ToolResult{}, nil }))
	must(t, err)
	finish(t, scope, run)
	events, err := store.Snapshot(t.Context(), source)
	must(t, err)
	if len(events) != len(recorded)+6 || events[2+len(recorded)].Kind != as.EventModelCallFinished {
		t.Fatal("unexpected event count or ordering", len(events))
	}
	for i := range recorded {
		if events[2+i].Kind != as.EventModelStreamChunk {
			t.Fatal(events[2+i].Kind)
		}
	}
	for _, offline := range []bool{false, true} {
		scope, run = newRun(t, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: store}, source)
		ctx := ContextWithRun(t.Context(), run)
		_, err = adapter.Stream(ctx, input, model.WithTemperature(1))
		requireError(t, err, as.ErrReplayMismatch)
		if offline {
			offlineAdapter, err := NewChatModel(nil, cfg)
			must(t, err)
			reader, err = offlineAdapter.Stream(ctx, input, model.WithTemperature(0))
			must(t, err)
		} else {
			reader, err = invoke(run)
			must(t, err)
		}
		replay, err := schema.ConcatMessageStream(reader)
		must(t, err)
		replayRef, ok := ModelCallRefFromMessage(replay)
		if !ok || replayRef == ref {
			t.Fatal("missing or reused replay reference")
		}
		replay.Extra = merged.Extra
		if !reflect.DeepEqual(merged, replay) {
			t.Fatal("replay differs")
		}
		_, err = run.ExecuteTool(ctx, replayRef, call, nil)
		must(t, err)
		finish(t, scope, run)
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
}

func TestConcurrentStreams(t *testing.T) {
	adapter, err := NewChatModel(streamFunc(func(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
		run, _ := RunFromContext(ctx)
		key, _ := ModelInvocationKeyFromContext(ctx)
		return schema.StreamReaderFromArray([]*schema.Message{{Content: run.ID() + string(key)}}), nil
	}), Config{})
	must(t, err)
	scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeLive})
	must(t, err)
	var wg sync.WaitGroup
	var runs []*as.Run
	for range 3 {
		run, err := scope.StartRun(t.Context(), as.RunOptions{})
		must(t, err)
		runs = append(runs, run)
		for _, key := range []as.ModelInvocationKey{"alpha", "beta"} {
			wg.Go(func() {
				reader, err := adapter.Stream(callContext(t.Context(), run, key), nil)
				if err != nil {
					t.Error(err)
					return
				}
				msg, err := schema.ConcatMessageStream(reader)
				if err != nil || msg.Content != run.ID()+string(key) {
					t.Error(msg, err)
				}
			})
		}
	}
	wg.Wait()
	for _, r := range runs {
		must(t, r.Finish(t.Context(), as.RunOutcome{Status: as.RunStatusSucceeded}))
	}
	must(t, scope.Close())
}
