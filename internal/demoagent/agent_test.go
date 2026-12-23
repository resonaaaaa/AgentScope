// Test coverage:
// - Final answers, tool conversations, and sequential tool calls.
// - Invalid responses and tool calls, call limits, cancellation, and timeouts.
package demoagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

type fakeModel struct {
	response agentscope.ModelResponse
	err      error
	generate func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error)
}

func (m fakeModel) Call(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	if m.generate != nil {
		return m.generate(ctx, request)
	}
	return m.response, m.err
}

type fakeTool struct {
	execute func(context.Context, json.RawMessage) (json.RawMessage, error)
}

func (f fakeTool) Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
	return f.execute(ctx, arguments)
}

func registerFakeTool(t *testing.T, registry *agentscope.ToolRegistry, name string, tool fakeTool) {
	t.Helper()
	if err := registry.Register(agentscope.ToolDefinition{Name: name, Parameters: json.RawMessage(`{"type":"object"}`)}, agentscope.ToolExecutorFunc(func(ctx context.Context, c agentscope.ToolCallRequest) (agentscope.ToolResult, error) {
		out, err := tool.Execute(ctx, c.Arguments)
		return agentscope.ToolResult{Output: out}, err
	})); err != nil {
		t.Fatalf("Register(%q): %v", name, err)
	}
}

func TestAgentFinalAnswer(t *testing.T) {
	temperature := 0.0
	config := AgentConfig{
		ModelName:    "demo-model",
		SystemPrompt: "Follow the rules",
		Parameters:   agentscope.ModelParameters{Temperature: &temperature, ToolChoice: agentscope.ToolChoiceNone},
	}
	want := agentscope.Message{Role: agentscope.RoleAssistant, Content: "Approved"}
	calls := 0
	model := fakeModel{generate: func(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
		calls++
		if ctx == nil || request.Model != config.ModelName || !reflect.DeepEqual(request.Parameters, config.Parameters) {
			t.Errorf("model request configuration = %+v", request)
		}
		if !reflect.DeepEqual(request.Messages, []agentscope.Message{
			{Role: agentscope.RoleSystem, Content: config.SystemPrompt},
			{Role: agentscope.RoleUser, Content: "Check order"},
		}) {
			t.Errorf("initial messages = %+v", request.Messages)
		}
		if len(request.Tools) != 0 {
			t.Errorf("tools = %+v; want none", request.Tools)
		}
		return agentscope.ModelResponse{Message: want, FinishReason: agentscope.FinishReasonStop}, nil
	}}
	got, err := NewAgent(testRun(t), model, nil, config).Run(context.Background(), "Check order")
	if err != nil || !reflect.DeepEqual(got, want) || calls != 1 {
		t.Fatalf("Run() = %+v, %v; model calls = %d", got, err, calls)
	}
}

func TestAgentToolConversation(t *testing.T) {
	var registry agentscope.ToolRegistry
	ctx := context.WithValue(context.Background(), struct{}{}, "run")
	call := agentscope.ToolCall{ID: "call_1", Name: "get_product_info", Arguments: json.RawMessage(`{"id":"P1001"}`)}
	toolResult := json.RawMessage(`{"status":"approved"}`)
	toolCalls := 0
	registerFakeTool(t, &registry, call.Name, fakeTool{execute: func(gotCtx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
		toolCalls++
		if gotCtx.Value(struct{}{}) != ctx.Value(struct{}{}) || !reflect.DeepEqual(arguments, call.Arguments) {
			t.Errorf("tool received context %v and arguments %s", gotCtx, arguments)
		}
		return toolResult, nil
	}})
	assistantCall := agentscope.Message{Role: agentscope.RoleAssistant, ToolCalls: []agentscope.ToolCall{call}}
	answer := agentscope.Message{Role: agentscope.RoleAssistant, Content: "Approved"}
	modelCalls := 0
	model := fakeModel{generate: func(gotCtx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
		modelCalls++
		if gotCtx.Value(struct{}{}) != ctx.Value(struct{}{}) || len(request.Tools) != 1 || request.Tools[0].Name != call.Name {
			t.Errorf("model received context %v and tools %+v", gotCtx, request.Tools)
		}
		switch modelCalls {
		case 1:
			if !reflect.DeepEqual(request.Messages, []agentscope.Message{{Role: agentscope.RoleUser, Content: "Check P1001"}}) {
				t.Errorf("first request messages = %+v", request.Messages)
			}
			return agentscope.ModelResponse{Message: assistantCall, FinishReason: agentscope.FinishReasonToolCall}, nil
		case 2:
			want := []agentscope.Message{
				{Role: agentscope.RoleUser, Content: "Check P1001"},
				assistantCall,
				{Role: agentscope.RoleTool, ToolCallID: call.ID, Content: string(toolResult)},
			}
			if !reflect.DeepEqual(request.Messages, want) {
				t.Errorf("second request messages = %+v; want %+v", request.Messages, want)
			}
			return agentscope.ModelResponse{Message: answer, FinishReason: agentscope.FinishReasonStop}, nil
		default:
			t.Fatalf("unexpected model call %d", modelCalls)
			return agentscope.ModelResponse{}, nil
		}
	}}
	got, err := NewAgent(testRun(t), model, &registry, AgentConfig{ModelName: "demo-model"}).Run(ctx, "Check P1001")
	if err != nil || !reflect.DeepEqual(got, answer) || modelCalls != 2 || toolCalls != 1 {
		t.Fatalf("Run() = %+v, %v; model calls = %d, tool calls = %d", got, err, modelCalls, toolCalls)
	}
}

func TestAgentSequentialToolCalls(t *testing.T) {
	var registry agentscope.ToolRegistry
	toolCalls := 0
	registerFakeTool(t, &registry, "lookup", fakeTool{execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
		toolCalls++
		return json.RawMessage(`{"ok":true}`), nil
	}})
	modelCalls := 0
	model := fakeModel{generate: func(_ context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
		modelCalls++
		if len(request.Messages) != modelCalls*2-1 {
			t.Errorf("model call %d saw %d messages", modelCalls, len(request.Messages))
		}
		if modelCalls <= 2 {
			return agentscope.ModelResponse{
				Message:      agentscope.Message{Role: agentscope.RoleAssistant, ToolCalls: []agentscope.ToolCall{{ID: fmt.Sprintf("call_%d", modelCalls), Name: "lookup", Arguments: json.RawMessage(`{}`)}}},
				FinishReason: agentscope.FinishReasonToolCall,
			}, nil
		}
		return agentscope.ModelResponse{Message: agentscope.Message{Role: agentscope.RoleAssistant, Content: "done"}, FinishReason: agentscope.FinishReasonStop}, nil
	}}
	got, err := NewAgent(testRun(t), model, &registry, AgentConfig{MaxModelCall: 3}).Run(context.Background(), "start")
	if err != nil || got.Content != "done" || modelCalls != 3 || toolCalls != 2 {
		t.Fatalf("Run() = %+v, %v; model calls = %d, tool calls = %d", got, err, modelCalls, toolCalls)
	}
}

func TestAgentToolAndResponseErrors(t *testing.T) {
	toolFailure := errors.New("tool failed")
	cases := []struct {
		name       string
		response   agentscope.ModelResponse
		tool       fakeTool
		noRegistry bool
		want       error
		cause      error
	}{
		{name: "missing calls", response: toolResponse(), want: ErrMissingToolCalls},
		{name: "multiple calls", response: toolResponse(toolCall("lookup"), agentscope.ToolCall{ID: "second", Name: "lookup", Arguments: []byte("{}")}), want: ErrMultipleToolCalls},
		{name: "no registry", response: toolResponse(toolCall("lookup")), noRegistry: true, want: ErrNoToolRegistry},
		{name: "missing call ID", response: toolResponse(agentscope.ToolCall{Name: "lookup", Arguments: json.RawMessage(`{}`)}), want: ErrModelGeneration},
		{name: "unknown tool", response: toolResponse(toolCall("missing")), want: ErrToolExecution, cause: agentscope.ErrToolNotFound},
		{name: "invalid arguments", response: toolResponse(agentscope.ToolCall{ID: "call_1", Name: "lookup", Arguments: json.RawMessage(`{`)}), want: agentscope.ErrModelProtocol},
		{name: "tool failure", response: toolResponse(toolCall("lookup")), tool: fakeTool{execute: func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, toolFailure }}, want: ErrToolExecution, cause: toolFailure},
		{name: "invalid tool result", response: toolResponse(toolCall("lookup")), tool: fakeTool{execute: func(context.Context, json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`{`), nil }}, want: agentscope.ErrInvalidToolResult},
		{name: "stop with calls", response: agentscope.ModelResponse{Message: agentscope.Message{Role: agentscope.RoleAssistant, ToolCalls: []agentscope.ToolCall{toolCall("lookup")}}, FinishReason: agentscope.FinishReasonStop}, want: ErrPendingToolCalls},
		{name: "max length", response: agentscope.ModelResponse{Message: agentscope.Message{Role: agentscope.RoleAssistant}, FinishReason: agentscope.FinishReasonLength}, want: ErrModelMaxLength},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			var registry agentscope.ToolRegistry
			tool := tt.tool
			if tool.execute == nil {
				tool.execute = func(context.Context, json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }
			}
			registerFakeTool(t, &registry, "lookup", tool)
			var registryPtr *agentscope.ToolRegistry = &registry
			if tt.noRegistry {
				registryPtr = nil
			}
			_, err := NewAgent(testRun(t), fakeModel{response: tt.response}, registryPtr, AgentConfig{MaxModelCall: 2}).Run(context.Background(), "input")
			if !errors.Is(err, tt.want) || (tt.cause != nil && !errors.Is(err, tt.cause)) {
				t.Fatalf("Run() error = %v; want %v and cause %v", err, tt.want, tt.cause)
			}
		})
	}
}

func TestAgentInvalidToolCallID(t *testing.T) {
	var registry agentscope.ToolRegistry
	toolCalls := 0
	registerFakeTool(t, &registry, "lookup", fakeTool{execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
		toolCalls++
		return json.RawMessage(`{}`), nil
	}})
	_, err := NewAgent(testRun(t), fakeModel{response: toolResponse(agentscope.ToolCall{Name: "lookup", Arguments: json.RawMessage(`{}`)})}, &registry, AgentConfig{}).Run(context.Background(), "input")
	if !errors.Is(err, ErrModelGeneration) {
		t.Fatalf("Run() error = %v; want %v", err, ErrModelGeneration)
	}
	if toolCalls != 0 {
		t.Fatalf("Run() tool calls = %d; want 0", toolCalls)
	}
}

func TestAgentMaxCallsSkipsTool(t *testing.T) {
	var registry agentscope.ToolRegistry
	toolCalled := false
	registerFakeTool(t, &registry, "lookup", fakeTool{execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
		toolCalled = true
		return json.RawMessage(`{}`), nil
	}})
	_, err := NewAgent(testRun(t), fakeModel{response: toolResponse(toolCall("lookup"))}, &registry, AgentConfig{MaxModelCall: 1}).Run(context.Background(), "input")
	if !errors.Is(err, ErrMaxModelCall) || toolCalled {
		t.Fatalf("Run() error = %v; tool called = %v", err, toolCalled)
	}
}

func TestAgentLengthWithToolCallSkipsTool(t *testing.T) {
	var registry agentscope.ToolRegistry
	toolCalls := 0
	registerFakeTool(t, &registry, "lookup", fakeTool{execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
		toolCalls++
		return json.RawMessage(`{}`), nil
	}})
	response := agentscope.ModelResponse{
		Message: agentscope.Message{
			Role:      agentscope.RoleAssistant,
			ToolCalls: []agentscope.ToolCall{toolCall("lookup")},
		},
		FinishReason: agentscope.FinishReasonLength,
	}
	_, err := NewAgent(testRun(t), fakeModel{response: response}, &registry, AgentConfig{}).Run(context.Background(), "input")
	if !errors.Is(err, ErrModelMaxLength) || toolCalls != 0 {
		t.Fatalf("Run() error = %v; tool calls = %d", err, toolCalls)
	}
}

func TestAgentCancellationAndTimeout(t *testing.T) {
	t.Run("canceled before model call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		modelCalled := false
		model := fakeModel{generate: func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error) {
			modelCalled = true
			return agentscope.ModelResponse{}, nil
		}}
		_, err := NewAgent(testRun(t), model, nil, AgentConfig{}).Run(ctx, "input")
		if !errors.Is(err, context.Canceled) || modelCalled {
			t.Fatalf("Run() error = %v; model called = %v", err, modelCalled)
		}
	})
	t.Run("timeout during model call", func(t *testing.T) {
		model := fakeModel{generate: func(ctx context.Context, _ agentscope.ModelRequest) (agentscope.ModelResponse, error) {
			<-ctx.Done()
			return agentscope.ModelResponse{}, ctx.Err()
		}}
		_, err := NewAgent(testRun(t), model, nil, AgentConfig{Timeout: time.Millisecond}).Run(context.Background(), "input")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run() error = %v; want deadline exceeded", err)
		}
	})
}

func toolCall(name string) agentscope.ToolCall {
	return agentscope.ToolCall{ID: "call_1", Name: name, Arguments: json.RawMessage(`{}`)}
}

func toolResponse(calls ...agentscope.ToolCall) agentscope.ModelResponse {
	return agentscope.ModelResponse{
		Message:      agentscope.Message{Role: agentscope.RoleAssistant, ToolCalls: calls},
		FinishReason: agentscope.FinishReasonToolCall,
	}
}

func testRun(t *testing.T) *agentscope.Run {
	s, _ := agentscope.NewScope(agentscope.ScopeConfig{Mode: agentscope.ModeLive})
	r, err := s.StartRun(context.Background(), agentscope.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Finish(context.Background(), agentscope.RunOutcome{Status: agentscope.RunStatusSucceeded}); err != nil {
			t.Error(err)
		}
		s.Close()
	})
	return r
}
