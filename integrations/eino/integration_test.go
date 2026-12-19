package eino

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

func TestRecordReplayGraph(t *testing.T) {
	ctx := t.Context()
	store := new(recording.InMemoryRecorder).SDK()
	calls := new(atomic.Int32)
	var tripwire atomic.Bool
	provider := &fakeModel{calls: calls, generate: func(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
		if tripwire.Load() {
			return nil, errors.New("replay executed provider")
		}
		if messages[0].Extra != nil {
			return nil, errors.New("private metadata leaked")
		}
		o := model.GetCommonOptions(nil, opts...)
		if o.Model == nil || *o.Model != "override" || o.Temperature == nil || *o.Temperature != 0 || o.TopP == nil || *o.TopP != float32(0.9) || o.MaxTokens == nil || *o.MaxTokens != 100 || len(o.Tools) != 1 || o.Tools[0].Name != "echo" || o.ToolChoice == nil || *o.ToolChoice != schema.ToolChoiceAllowed {
			return nil, errors.New("provider options differ")
		}
		if _, ok := RunFromContext(ctx); !ok {
			return nil, ErrMissingRun
		}
		return &schema.Message{Role: schema.Assistant, Content: messages[0].Content, ToolCalls: []schema.ToolCall{{ID: "call", Function: schema.FunctionCall{Name: "echo", Arguments: `{ "x":"<" }`}}}, ResponseMeta: &schema.ResponseMeta{FinishReason: "tool_calls", Usage: &schema.TokenUsage{TotalTokens: 3}}}, nil
	}}
	config := Config{Model: "default", Temperature: ptr(0.8), TopP: ptr(0.9), MaxTokens: ptr(100)}
	base, err := NewChatModel(provider, config)
	must(t, err)
	bound, err := base.WithTools([]*schema.ToolInfo{{Name: "echo"}})
	must(t, err)
	graph := compose.NewGraph[[]*schema.Message, *schema.Message]()
	must(t, graph.AddChatModelNode("model", bound))
	must(t, graph.AddEdge(compose.START, "model"))
	must(t, graph.AddEdge("model", compose.END))
	runnable, err := graph.Compile(ctx)
	must(t, err)
	newInput := func(text string) []*schema.Message {
		return []*schema.Message{{Role: schema.User, Content: text, Extra: map[string]any{modelOriginKey: "old-ref"}}}
	}
	opts := []model.Option{model.WithModel("override"), model.WithTemperature(0), model.WithToolChoice(schema.ToolChoiceAllowed)}
	invoke := func(run *as.Run, text string) (*schema.Message, error) {
		return runnable.Invoke(callContext(ctx, run, "planner/0"), newInput(text), compose.WithChatModelOption(opts...))
	}
	scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeLive}, "")
	live, err := invoke(run, "live")
	must(t, err)
	if live.Content != "live" {
		t.Fatal(live)
	}
	finish(t, scope, run)

	// Shared graph with two concurrent Record Runs and the same logical key.
	recordScope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: store})
	must(t, err)
	names := []string{"a", "b"}
	var runs [2]*as.Run
	var refs [2]as.ModelCallRef
	for i := range runs {
		runs[i], err = recordScope.StartRun(ctx, as.RunOptions{})
		must(t, err)
	}
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			msg, err := invoke(runs[i], name)
			if err != nil {
				t.Error(err)
				return
			}
			ref, ok := ModelCallRefFromMessage(msg)
			if !ok || msg.Content != name || msg.ToolCalls[0].Function.Arguments != `{ "x":"<" }` {
				t.Errorf("response: %+v", msg)
				return
			}
			refs[i] = ref
		})
	}
	wg.Wait()
	if refs[0].ID() == "" || refs[1].ID() == "" || refs[0] == refs[1] {
		t.Fatal("invalid reference isolation")
	}
	for i, run := range runs {
		must(t, run.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded}))
		events, err := store.Snapshot(ctx, run.ID())
		must(t, err)
		if len(events) != 4 || events[1].Kind != as.EventModelCallStarted || events[2].Kind != as.EventModelCallFinished {
			t.Fatal(events)
		}
		var started struct{ Request as.ModelRequest }
		must(t, json.Unmarshal(events[1].Payload, &started))
		request := started.Request
		if request.Model != "override" || *request.Parameters.Temperature != 0 || *request.Parameters.TopP != float64(float32(0.9)) || *request.Parameters.MaxTokens != 100 || request.Parameters.ToolChoice != as.ToolChoiceAuto || request.Messages[0].Content != names[i] || len(request.Tools) != 1 || request.Tools[0].Name != "echo" {
			t.Fatalf("recorded request: %+v", request)
		}
	}
	must(t, recordScope.Close())
	tripwire.Store(true)
	for i := len(runs) - 1; i >= 0; i-- {
		recorded := runs[i]
		scope, replay := newRun(t, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: store}, recorded.ID())
		_, err = invoke(replay, "wrong")
		requireError(t, err, as.ErrReplayMismatch)
		msg, err := invoke(replay, names[i])
		must(t, err)
		ref, ok := ModelCallRefFromMessage(msg)
		if !ok || ref == refs[i] || msg.Content != names[i] || msg.ToolCalls[0].Function.Arguments != `{ "x":"<" }` || msg.ResponseMeta.Usage.TotalTokens != 3 {
			t.Fatal(msg)
		}
		finish(t, scope, replay)
	}
	offline, err := NewChatModel(nil, config)
	must(t, err)
	offlineBound, err := offline.WithTools([]*schema.ToolInfo{{Name: "echo"}})
	must(t, err)
	scope, replay := newRun(t, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: store}, runs[0].ID())
	_, err = offlineBound.Generate(callContext(ctx, replay, "planner/0"), newInput("a"), model.WithModel("different"), model.WithTemperature(0), model.WithToolChoice(schema.ToolChoiceAllowed))
	requireError(t, err, as.ErrReplayMismatch)
	msg, err := offlineBound.Generate(callContext(ctx, replay, "planner/0"), newInput("a"), opts...)
	must(t, err)
	if msg.Content != "a" || calls.Load() != 3 {
		t.Fatal(msg, calls.Load())
	}
	finish(t, scope, replay)
}

type failingRecorder struct{}

func (failingRecorder) Append(_ context.Context, event as.ExecutionEvent) error {
	if event.Kind == as.EventModelCallStarted {
		return errors.New("disk failure")
	}
	return nil
}

func TestRecorderFailure(t *testing.T) {
	scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeRecord, Recorder: failingRecorder{}}, "")
	calls := new(atomic.Int32)
	adapter, err := NewChatModel(&fakeModel{calls: calls}, Config{Model: "model"})
	must(t, err)
	_, err = adapter.Generate(callContext(t.Context(), run, "key"), nil)
	requireError(t, err, as.ErrRecording)
	if calls.Load() != 0 {
		t.Fatal("provider invoked after failed Started")
	}
	finish(t, scope, run)
}

func TestConcurrentParametersAndReferences(t *testing.T) {
	ctx := t.Context()
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	provider := &fakeModel{calls: new(atomic.Int32), generate: func(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
		o := model.GetCommonOptions(nil, opts...)
		run, _ := RunFromContext(ctx)
		key, _ := ModelInvocationKeyFromContext(ctx)
		entered <- struct{}{}
		<-release
		if key != "same" || run == nil || o.MaxTokens == nil || *o.MaxTokens != len(messages[0].Content) {
			return nil, errors.New("parameter or context contamination")
		}
		return &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: "same", Function: schema.FunctionCall{Name: "echo", Arguments: `{ "x":1 }`}}}}, nil
	}}
	adapter, err := NewChatModel(provider, Config{Model: "model"})
	must(t, err)
	scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeLive})
	must(t, err)
	var runs [2]*as.Run
	var refs [2]as.ModelCallRef
	for i := range runs {
		runs[i], err = scope.StartRun(ctx, as.RunOptions{})
		must(t, err)
	}
	var wg sync.WaitGroup
	for i, text := range []string{"a", "long"} {
		wg.Go(func() {
			msg, err := adapter.Generate(callContext(ctx, runs[i], "same"), []*schema.Message{{Role: schema.User, Content: text}}, model.WithMaxTokens(len(text)))
			if err != nil {
				t.Error(err)
				return
			}
			ref, ok := ModelCallRefFromMessage(msg)
			if !ok {
				t.Error("missing ref")
				return
			}
			refs[i] = ref
		})
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			wg.Wait()
			t.Fatal("provider did not enter both concurrent executions")
		}
	}
	close(release)
	wg.Wait()
	execute := as.ToolExecutorFunc(func(context.Context, as.ToolCallRequest) (as.ToolResult, error) {
		return as.ToolResult{Output: []byte("42")}, nil
	})
	call := as.ToolCall{ID: "same", Name: "echo", Arguments: []byte(`{ "x":1 }`)}
	for i, run := range runs {
		_, err = run.ExecuteTool(ctx, refs[1-i], call, execute)
		requireError(t, err, as.ErrInvalidModelCallRef)
		_, err = run.ExecuteTool(ctx, refs[i], call, execute)
		must(t, err)
		must(t, run.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded}))
	}
	must(t, scope.Close())
}
