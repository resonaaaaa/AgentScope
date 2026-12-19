package eino

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type testTool struct {
	name   string
	invoke func(context.Context, string, ...tool.Option) (string, error)
}

func (t *testTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.name}, nil
}
func (t *testTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	return t.invoke(ctx, args, opts...)
}
func toolCall(id, name, args string) schema.ToolCall {
	return schema.ToolCall{ID: id, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: args}}
}
func planModel(t *testing.T, node *ToolsNode, calls ...schema.ToolCall) model.ToolCallingChatModel {
	t.Helper()
	base, err := NewChatModel(&fakeModel{calls: new(atomic.Int32), generate: func(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
		return &schema.Message{Role: schema.Assistant, ToolCalls: calls}, nil
	}}, Config{Model: "planner"})
	must(t, err)
	infos, err := node.ToolInfos()
	must(t, err)
	bound, err := base.WithTools(infos)
	must(t, err)
	return bound
}
func TestToolSourceAndStaticSet(t *testing.T) {
	var count atomic.Int32
	const raw = ` { "x": 1.0, "s":"<" } `
	native := &testTool{"echo", func(ctx context.Context, args string, opts ...tool.Option) (string, error) {
		count.Add(1)
		if args != raw || compose.GetToolCallID(ctx) != "id" || len(opts) != 1 {
			return "", errors.New("lost arguments, ID or option")
		}
		return args, nil
	}}
	for _, tools := range [][]tool.BaseTool{nil, {nil}, {(*testTool)(nil)}, {native, native}} {
		if _, err := NewToolsNode(tools, ToolConfig{}); err == nil {
			t.Fatal("invalid tool set accepted")
		}
	}
	node, err := NewToolsNode([]tool.BaseTool{native}, ToolConfig{})
	must(t, err)
	native.name = "changed"
	scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeLive}, "")
	other, run2 := newRun(t, as.ScopeConfig{Mode: as.ModeLive}, "")
	ctx := ContextWithRun(t.Context(), run)
	msg, err := planModel(t, node, toolCall("id", "echo", raw)).Generate(callContext(ctx, run, "plan"), nil)
	must(t, err)
	_, err = node.Invoke(t.Context(), msg)
	requireError(t, err, ErrMissingRun)
	_, err = node.Invoke(ctx, &schema.Message{Role: schema.Assistant, ToolCalls: msg.ToolCalls})
	requireError(t, err, as.ErrInvalidModelCallRef)
	_, err = node.Invoke(ContextWithRun(ctx, run2), msg)
	requireError(t, err, as.ErrInvalidModelCallRef)
	for _, bad := range []schema.ToolCall{toolCall("id", "echo", `{"x":1.0,"s":"<"}`), toolCall("other", "echo", raw), toolCall("", "echo", raw)} {
		copyMsg := *msg
		copyMsg.ToolCalls = []schema.ToolCall{bad}
		_, err = node.Invoke(ctx, &copyMsg)
		requireError(t, err, as.ErrToolCallMismatch)
	}
	replacement := &testTool{"echo", func(context.Context, string, ...tool.Option) (string, error) { return "", errors.New("replaced tool") }}
	out, err := node.Invoke(ctx, msg, compose.WithToolList(replacement), compose.WithToolOption(tool.Option{}))
	must(t, err)
	if len(out) != 1 || out[0].Content != raw || out[0].ToolCallID != "id" || out[0].Role != schema.Tool {
		t.Fatal(out)
	}
	_, err = ToAgentScopeMessages(out)
	must(t, err)
	_, err = node.Invoke(ctx, msg)
	requireError(t, err, as.ErrToolInvocationAlreadyUsed)
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
	finish(t, scope, run)
	finish(t, other, run2)
}

type rejectTool struct{}

var errToolFailure = errors.New("tool failure")

func (rejectTool) Append(_ context.Context, e as.ExecutionEvent) error {
	if e.Kind == as.EventToolCallStarted {
		return errToolFailure
	}
	return nil
}
func TestToolErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config as.ScopeConfig
		want   error
		calls  int32
	}{
		{"executor", as.ScopeConfig{Mode: as.ModeLive}, errToolFailure, 1},
		{"recorder", as.ScopeConfig{Mode: as.ModeRecord, Recorder: rejectTool{}}, as.ErrRecording, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			node, err := NewToolsNode([]tool.BaseTool{&testTool{"fail", func(context.Context, string, ...tool.Option) (string, error) {
				count.Add(1)
				return "", errToolFailure
			}}}, ToolConfig{})
			must(t, err)
			scope, run := newRun(t, tc.config, "")
			ctx := callContext(t.Context(), run, "plan")
			msg, err := planModel(t, node, toolCall("id", "fail", "{}")).Generate(ctx, nil)
			must(t, err)
			_, err = node.Invoke(ctx, msg)
			requireError(t, err, tc.want)
			if count.Load() != tc.calls {
				t.Fatal(count.Load())
			}
			finish(t, scope, run)
		})
	}
}
