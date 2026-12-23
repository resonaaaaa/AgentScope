// Test coverage:
// - Adapter generation and ordinary request and response conversion.
// - Tool calls, definitions, choices, JSON arguments, and finish reasons.
// - Invalid names, mapping failures, cancellation, and provider errors.
package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

func requireAdapter(t *testing.T, client *Client) *Adapter {
	t.Helper()
	adapter, err := NewAdapter(client)
	if err != nil {
		t.Fatalf("NewAdapter: %v", err)
	}
	return adapter
}

func TestAdapterCall(t *testing.T) {
	client, _ := newTLSClient(t, func(w http.ResponseWriter, r *http.Request) {
		var request deepSeekRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
		} else if request.Model != "deepseek-flash" || len(request.Messages) != 1 ||
			request.Messages[0].Content == nil || *request.Messages[0].Content != "Hello" ||
			request.Thinking.Type != "disabled" {
			t.Errorf("DeepSeek request = %+v", request)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	})
	var model agentscope.ModelExecutor = requireAdapter(t, client)
	response, err := model.Call(context.Background(), agentscope.ModelRequest{
		Model: "deepseek-flash", Messages: []agentscope.Message{{Role: agentscope.RoleUser, Content: "Hello"}},
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if response.Message.Role != agentscope.RoleAssistant || response.Message.Content != "Hi" ||
		response.FinishReason != agentscope.FinishReasonStop || response.Usage == nil ||
		response.Usage.TotalTokens != 3 {
		t.Errorf("ModelResponse = %+v", response)
	}
}

func TestAdapterGenerateErrors(t *testing.T) {
	request := agentscope.ModelRequest{
		Model: "deepseek-flash", Messages: []agentscope.Message{{Role: agentscope.RoleUser, Content: "Hello"}},
	}
	if _, err := NewAdapter(nil); err == nil {
		t.Fatal("nil client was accepted")
	}
	var nilAdapter *Adapter
	if _, err := nilAdapter.Call(context.Background(), request); err == nil {
		t.Fatal("nil adapter was accepted")
	}

	var calls atomic.Int32
	client, _ := newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Hi"},"finish_reason":"stop"}]}`)
	})
	invalid := request
	invalid.Messages = []agentscope.Message{{Role: agentscope.Role("unknown"), Content: "Hello"}}
	if _, err := requireAdapter(t, client).Call(context.Background(), invalid); err == nil || calls.Load() != 0 {
		t.Fatalf("request mapping error = %v; server calls = %d", err, calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := requireAdapter(t, client).Call(ctx, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("context error = %v; want context.Canceled", err)
	}

	apiClient, _ := newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"type":"rate_limit","code":"slow_down","message":"retry later"}}`)
	})
	_, err := requireAdapter(t, apiClient).Call(context.Background(), request)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("API error = %v; want HTTP 429 APIError", err)
	}

	badResponseClient, _ := newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Hi"},"finish_reason":"unknown"}]}`)
	})
	if _, err := requireAdapter(t, badResponseClient).Call(context.Background(), request); err == nil {
		t.Fatal("response mapping accepted unknown finish reason")
	}
}

func TestOrdinaryRequestConversion(t *testing.T) {
	zero := 0.0
	maxTokens := 128
	request := agentscope.ModelRequest{
		Model: "deepseek-flash",
		Messages: []agentscope.Message{
			{Role: agentscope.RoleSystem, Content: "Be concise"},
			{Role: agentscope.RoleUser, Content: "Hello"},
			{Role: agentscope.RoleAssistant, Content: "Hi"},
		},
		Parameters: agentscope.ModelParameters{
			Temperature: &zero, MaxTokens: &maxTokens, ToolChoice: agentscope.ToolChoiceAuto,
		},
	}
	got, err := toDeepSeekRequest(request)
	if err != nil {
		t.Fatalf("toDeepSeekRequest: %v", err)
	}
	if got.Model != request.Model || got.ToolChoice != "auto" || got.Stream || got.Thinking.Type != "disabled" {
		t.Errorf("request metadata = %+v", got)
	}
	if got.Temperature == nil || *got.Temperature != 0 || got.MaxTokens == nil || *got.MaxTokens != 128 || got.TopP != nil {
		t.Errorf("request parameters = %+v", got)
	}
	if len(got.Messages) != 3 {
		t.Fatalf("message count = %d; want 3", len(got.Messages))
	}
	for i, want := range request.Messages {
		message := got.Messages[i]
		if message.Role != string(want.Role) || message.Content == nil || *message.Content != want.Content || len(message.ToolCalls) != 0 {
			t.Errorf("message %d = %+v; want %+v", i, message, want)
		}
	}
}

func TestOrdinaryResponseConversion(t *testing.T) {
	content := "Answer"
	response := deepSeekResponse{
		Choices: []deepSeekChoice{{
			Message: deepSeekMessage{Role: "assistant", Content: &content}, FinishReason: "stop",
		}},
		Usage: &deepSeekUsage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5},
	}
	converted, err := toDeepSeekResponse(response)
	if err != nil {
		t.Fatalf("toDeepSeekResponse: %v", err)
	}
	if converted.Message.Role != agentscope.RoleAssistant || converted.Message.Content != content || converted.FinishReason != agentscope.FinishReasonStop {
		t.Errorf("response = %+v", converted)
	}
	if converted.Usage == nil || *converted.Usage != (agentscope.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}) {
		t.Errorf("usage = %+v", converted.Usage)
	}
}

func TestFinishReasonLength(t *testing.T) {
	response := deepSeekResponse{
		Choices: []deepSeekChoice{{
			Message:      deepSeekMessage{Role: "assistant", Content: new(string)},
			FinishReason: "length",
		}},
	}
	converted, err := toDeepSeekResponse(response)
	if err != nil {
		t.Fatalf("toDeepSeekResponse: %v", err)
	}
	if converted.FinishReason != agentscope.FinishReasonLength {
		t.Errorf("finish reason = %q; want %q", converted.FinishReason, agentscope.FinishReasonLength)
	}
	response.Choices[0].Message.ToolCalls = []deepSeekToolCall{{
		ID: "call_1", Type: "function",
		Function: deepSeekCallFunction{Name: "lookup", Arguments: `{}`},
	}}
	if _, err := toDeepSeekResponse(response); err == nil {
		t.Fatal("length with tool calls was accepted")
	}
}

func TestRejectsWhitespaceNames(t *testing.T) {
	for _, name := range []string{" ", "\t", " lookup", "lookup "} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			base := agentscope.ModelRequest{
				Model:    "deepseek-flash",
				Messages: []agentscope.Message{{Role: agentscope.RoleUser, Content: "Hello"}},
			}
			request := base
			request.Model = name
			if _, err := toDeepSeekRequest(request); err == nil {
				t.Error("model name was accepted")
			}
			request = base
			request.Tools = []agentscope.ToolDefinition{{Name: name, Parameters: json.RawMessage(`{}`)}}
			if _, err := toDeepSeekRequest(request); err == nil {
				t.Error("tool definition name was accepted")
			}
			request = base
			request.Messages = []agentscope.Message{{
				Role:      agentscope.RoleAssistant,
				ToolCalls: []agentscope.ToolCall{{ID: "call_1", Name: name, Arguments: json.RawMessage(`{}`)}},
			}}
			if _, err := toDeepSeekRequest(request); err == nil {
				t.Error("request tool call name was accepted")
			}
			response := deepSeekResponse{Choices: []deepSeekChoice{{
				Message: deepSeekMessage{Role: "assistant", ToolCalls: []deepSeekToolCall{{
					ID: "call_1", Type: "function",
					Function: deepSeekCallFunction{Name: name, Arguments: `{}`},
				}}},
				FinishReason: "tool_calls",
			}}}
			if _, err := toDeepSeekResponse(response); err == nil {
				t.Error("response tool call name was accepted")
			}
		})
	}
}

func TestAssistantToolCallConversion(t *testing.T) {
	arguments := json.RawMessage(`{"product_id":"P1001"}`)
	request := agentscope.ModelRequest{
		Model: "deepseek-flash",
		Messages: []agentscope.Message{
			{Role: agentscope.RoleAssistant, ToolCalls: []agentscope.ToolCall{{ID: "call_1", Name: "lookup", Arguments: arguments}}},
			{Role: agentscope.RoleTool, ToolCallID: "call_1", Content: `{"name":"Product"}`},
		},
	}
	got, err := toDeepSeekRequest(request)
	if err != nil {
		t.Fatalf("toDeepSeekRequest: %v", err)
	}
	assistant := got.Messages[0]
	if assistant.Content != nil || len(assistant.ToolCalls) != 1 {
		t.Fatalf("assistant message = %+v", assistant)
	}
	call := assistant.ToolCalls[0]
	if call.ID != "call_1" || call.Type != "function" || call.Function.Name != "lookup" || call.Function.Arguments != string(arguments) {
		t.Errorf("tool call = %+v", call)
	}
	toolMessage := got.Messages[1]
	if toolMessage.Role != "tool" || toolMessage.ToolCallID != "call_1" || toolMessage.Content == nil || *toolMessage.Content != request.Messages[1].Content {
		t.Errorf("tool message = %+v", toolMessage)
	}

	response := deepSeekResponse{Choices: []deepSeekChoice{{
		Message: deepSeekMessage{Role: "assistant", ToolCalls: []deepSeekToolCall{{
			ID: "call_1", Type: "function",
			Function: deepSeekCallFunction{Name: "lookup", Arguments: string(arguments)},
		}}},
		FinishReason: "tool_calls",
	}}}
	converted, err := toDeepSeekResponse(response)
	if err != nil {
		t.Fatalf("toDeepSeekResponse: %v", err)
	}
	if converted.Message.Content != "" || converted.FinishReason != agentscope.FinishReasonToolCall || converted.Usage != nil {
		t.Errorf("response metadata = %+v", converted)
	}
	if !reflect.DeepEqual(converted.Message.ToolCalls, request.Messages[0].ToolCalls) {
		t.Errorf("tool calls = %+v; want %+v", converted.Message.ToolCalls, request.Messages[0].ToolCalls)
	}
}

func TestToolDefinitionConversion(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)
	request := agentscope.ModelRequest{
		Model:    "deepseek-flash",
		Messages: []agentscope.Message{{Role: agentscope.RoleUser, Content: "Check"}},
		Tools: []agentscope.ToolDefinition{
			{Name: "lookup", Description: "Find a product", Parameters: schema},
			{Name: "search", Description: "Search documents", Parameters: json.RawMessage(`{"type":"object"}`)},
		},
	}
	got, err := toDeepSeekRequest(request)
	if err != nil {
		t.Fatalf("toDeepSeekRequest: %v", err)
	}
	if len(got.Tools) != 2 {
		t.Fatalf("tool count = %d; want 2", len(got.Tools))
	}
	for i, want := range request.Tools {
		tool := got.Tools[i]
		if tool.Type != "function" || tool.Function.Name != want.Name || tool.Function.Description != want.Description || !reflect.DeepEqual(tool.Function.Parameters, want.Parameters) {
			t.Errorf("tool %d = %+v; want %+v", i, tool, want)
		}
	}
	schema[0] = '['
	if string(got.Tools[0].Function.Parameters) != `{"type":"object","properties":{"id":{"type":"string"}}}` {
		t.Error("converted schema shares request bytes")
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	var wire struct {
		Tools []struct {
			Function struct {
				Parameters map[string]any `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil || wire.Tools[0].Function.Parameters["type"] != "object" {
		t.Fatalf("schema was not encoded as a JSON object: %s, %v", encoded, err)
	}
}

func TestToolChoiceConversion(t *testing.T) {
	tests := []struct {
		name    string
		choice  agentscope.ToolChoice
		want    string
		wantErr bool
	}{
		{name: "unset", choice: "", want: ""},
		{name: "none", choice: agentscope.ToolChoiceNone, want: "none"},
		{name: "auto", choice: agentscope.ToolChoiceAuto, want: "auto"},
		{name: "required", choice: agentscope.ToolChoiceRequired, want: "required"},
		{name: "unknown", choice: "sometimes", wantErr: true},
		{name: "wrong case", choice: "AUTO", wantErr: true},
		{name: "two choices", choice: "auto,required", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := agentscope.ModelRequest{
				Model:      "deepseek-flash",
				Messages:   []agentscope.Message{{Role: agentscope.RoleUser, Content: "Hello"}},
				Parameters: agentscope.ModelParameters{ToolChoice: tt.choice},
			}
			converted, err := toDeepSeekRequest(request)
			if tt.wantErr {
				if err == nil {
					t.Fatal("unsupported tool choice was accepted")
				}
				return
			}
			if err != nil {
				t.Fatalf("toDeepSeekRequest: %v", err)
			}
			if converted.ToolChoice != tt.want {
				t.Errorf("ToolChoice = %q; want %q", converted.ToolChoice, tt.want)
			}
			encoded, err := json.Marshal(converted)
			if err != nil {
				t.Fatalf("marshal DeepSeek request: %v", err)
			}
			var wire map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &wire); err != nil {
				t.Fatalf("unmarshal DeepSeek request: %v", err)
			}
			value, present := wire["tool_choice"]
			if tt.want == "" {
				if present {
					t.Errorf("unset tool_choice should be omitted: %s", encoded)
				}
				return
			}
			var wireChoice string
			if !present || json.Unmarshal(value, &wireChoice) != nil || wireChoice != tt.want {
				t.Errorf("JSON tool_choice = %s; want %q", value, tt.want)
			}
		})
	}
}

func TestIsJSONObject(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{`{}`, true},
		{`  {"id":"P1001","options":[1,2]}  `, true},
		{`null`, false},
		{`[]`, false},
		{`"text"`, false},
		{`42`, false},
		{`{"id":`, false},
		{``, false},
	}
	for _, tt := range tests {
		if got := isJSONObject([]byte(tt.input)); got != tt.want {
			t.Errorf("isJSONObject(%q) = %v; want %v", tt.input, got, tt.want)
		}
	}
}

func TestToolArgumentsRequireJSONObject(t *testing.T) {
	for _, arguments := range []string{`null`, `[]`, `"text"`, `42`, `{"id":`} {
		t.Run(arguments, func(t *testing.T) {
			request := agentscope.ModelRequest{
				Model: "deepseek-flash",
				Messages: []agentscope.Message{{
					Role: agentscope.RoleAssistant,
					ToolCalls: []agentscope.ToolCall{{
						ID: "call_1", Name: "lookup", Arguments: json.RawMessage(arguments),
					}},
				}},
			}
			if _, err := toDeepSeekRequest(request); err == nil {
				t.Fatal("request conversion accepted non-object arguments")
			}
			response := deepSeekResponse{Choices: []deepSeekChoice{{
				Message: deepSeekMessage{
					Role: "assistant",
					ToolCalls: []deepSeekToolCall{{
						ID: "call_1", Type: "function",
						Function: deepSeekCallFunction{Name: "lookup", Arguments: arguments},
					}},
				},
				FinishReason: "tool_calls",
			}}}
			if _, err := toDeepSeekResponse(response); err == nil {
				t.Fatal("response conversion accepted non-object arguments")
			}
		})
	}
}

func TestStopRejectsToolCalls(t *testing.T) {
	response := deepSeekResponse{Choices: []deepSeekChoice{{
		Message:      deepSeekMessage{Role: "assistant"},
		FinishReason: string(agentscope.FinishReasonStop),
	}}}
	if _, err := toDeepSeekResponse(response); err != nil {
		t.Fatalf("stop without tool calls: %v", err)
	}

	response.Choices[0].Message.ToolCalls = []deepSeekToolCall{{
		ID: "call_1", Type: "function",
		Function: deepSeekCallFunction{Name: "lookup", Arguments: `{}`},
	}}
	if _, err := toDeepSeekResponse(response); err == nil {
		t.Fatal("stop with tool calls was accepted")
	}
}

func TestToolCallsFinishReasonRequiresToolCalls(t *testing.T) {
	response := deepSeekResponse{
		Choices: []deepSeekChoice{{
			Message: deepSeekMessage{
				Role: "assistant",
			},
			FinishReason: "tool_calls",
		}},
	}

	_, err := toDeepSeekResponse(response)
	if err == nil {
		t.Fatal("tool_calls without tool calls was accepted")
	}
}

func TestRejectsReasoningContent(t *testing.T) {
	for _, tt := range []struct {
		name      string
		reasoning *string
		wantErr   bool
	}{
		{name: "nil", reasoning: nil, wantErr: false},
		{name: "empty", reasoning: new(""), wantErr: false},
		{name: "non-empty", reasoning: new("step by step"), wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := "answer"
			resp := deepSeekResponse{Choices: []deepSeekChoice{{
				Message:      deepSeekMessage{Role: "assistant", Content: &content, ReasoningContent: tt.reasoning},
				FinishReason: string(agentscope.FinishReasonStop),
			}}}
			_, err := toDeepSeekResponse(resp)
			if (err != nil) != tt.wantErr {
				t.Fatalf("toDeepSeekResponse error = %v, wantErr=%v", err, tt.wantErr)
			}
		})
	}
}

func TestRunModelCallOnce(t *testing.T) {
	var calls atomic.Int32
	client, _ := newTLSClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	})
	scope, _ := agentscope.NewScope(agentscope.ScopeConfig{Mode: agentscope.ModeLive})
	defer scope.Close()
	run, err := scope.StartRun(t.Context(), agentscope.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := run.ModelCall(t.Context(), agentscope.ModelRequest{Model: "deepseek-flash", Messages: []agentscope.Message{{Role: agentscope.RoleUser, Content: "hello"}}}, requireAdapter(t, client), agentscope.ModelCallOptions{InvocationKey: "main"})
	if err != nil || calls.Load() != 1 || got.Message.Content != "ok" || got.Usage == nil || got.Usage.TotalTokens != 3 {
		t.Fatal(calls.Load(), got, err)
	}
	if err = run.Finish(t.Context(), agentscope.RunOutcome{Status: agentscope.RunStatusSucceeded, Output: agentscope.MessageEvidence(got.Message)}); err != nil {
		t.Fatal(err)
	}
}
