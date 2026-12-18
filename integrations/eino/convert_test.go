package eino

import (
	"errors"
	"reflect"
	"testing"

	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func requireError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func TestMessageConversion(t *testing.T) {
	for _, role := range []schema.RoleType{schema.System, schema.User, schema.Assistant, schema.Tool} {
		msg := &schema.Message{Role: role, Content: "text", Extra: map[string]any{modelOriginKey: "old"}}
		if role == schema.Tool {
			msg.ToolCallID = "id"
		}
		if role == schema.Assistant {
			msg.ToolCalls = []schema.ToolCall{
				{ID: "second", Type: "function", Function: schema.FunctionCall{Name: "f", Arguments: `{ "x": "\u003c" }`}},
				{ID: "first", Function: schema.FunctionCall{Name: "g", Arguments: "{}"}},
			}
		}
		got, err := ToAgentScopeMessage(msg)
		must(t, err)
		back, err := ToEinoMessage(got)
		must(t, err)
		if back.Role != role || back.Content != msg.Content || back.ToolCallID != msg.ToolCallID || back.Extra != nil {
			t.Fatal(back)
		}
		for i, call := range back.ToolCalls {
			if call.ID != msg.ToolCalls[i].ID || call.Function != msg.ToolCalls[i].Function {
				t.Fatal(call)
			}
			got.ToolCalls[i].Arguments[0] = 'x'
			if call.Function.Arguments[0] != '{' {
				t.Fatal("aliased arguments")
			}
		}
	}
	for _, msg := range []*schema.Message{nil, {Role: "unknown"}, {Role: schema.User, Extra: map[string]any{"unknown": true}}, {Role: schema.User, Name: "name"}} {
		_, err := ToAgentScopeMessage(msg)
		requireError(t, err, ErrUnsupportedMessage)
	}
	_, err := ToAgentScopeMessage(&schema.Message{Role: schema.User, MultiContent: []schema.ChatMessagePart{{}}})
	requireError(t, err, ErrUnsupportedContent)
	_, err = ToEinoMessage(as.Message{Role: "other"})
	requireError(t, err, ErrUnsupportedMessage)
	if msgs, err := ToAgentScopeMessages(nil); err != nil || msgs != nil {
		t.Fatal(msgs, err)
	}
	if msgs, err := ToAgentScopeMessages([]*schema.Message{}); err != nil || msgs == nil || len(msgs) != 0 {
		t.Fatal(msgs, err)
	}
}

func TestToolConversion(t *testing.T) {
	for _, raw := range []string{"", "[]", "null", "1", "{"} {
		_, err := ToAgentScopeToolCall(schema.ToolCall{ID: "a", Function: schema.FunctionCall{Name: "f", Arguments: raw}})
		requireError(t, err, ErrUnsupportedToolCall)
		requireError(t, err, ErrInvalidJSON)
	}
	_, err := ToAgentScopeToolCall(schema.ToolCall{ID: "a", Type: "other", Function: schema.FunctionCall{Name: "f", Arguments: "{}"}})
	requireError(t, err, ErrUnsupportedToolCall)
	_, err = ToEinoToolCall(as.ToolCall{Name: "f", Arguments: []byte("{}")})
	requireError(t, err, ErrUnsupportedToolCall)
	info := &schema.ToolInfo{Name: "f", Desc: "data", ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
		"name":  {Type: schema.String, Required: true},
		"items": {Type: schema.Array, ElemInfo: &schema.ParameterInfo{Type: schema.Integer}},
	})}
	def, err := ToAgentScopeToolDefinition(info)
	must(t, err)
	back, err := ToEinoToolInfo(def)
	must(t, err)
	actual, err := ToAgentScopeToolDefinition(back)
	must(t, err)
	if !reflect.DeepEqual(def, actual) {
		t.Fatalf("%s != %s", def.Parameters, actual.Parameters)
	}
	def.Parameters[0] = 'x'
	again, err := ToAgentScopeToolDefinition(back)
	must(t, err)
	if again.Parameters[0] != '{' {
		t.Fatal("aliased schema")
	}
	for _, raw := range []string{"[]", `{"type":"string"}`, `{"properties":{"name":{"anyOf":[]}}}`, `{"type":"object","custom":true}`, `{"properties":[]}`} {
		_, err := ToEinoToolInfo(as.ToolDefinition{Name: "f", Parameters: []byte(raw)})
		requireError(t, err, ErrUnsupportedToolSchema)
	}
	_, err = ToAgentScopeToolDefinition(nil)
	requireError(t, err, ErrUnsupportedToolSchema)
	_, err = ToAgentScopeToolDefinition(&schema.ToolInfo{Name: "broken", ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{"x": nil})})
	requireError(t, err, ErrUnsupportedToolSchema)
	noArgs, err := ToAgentScopeToolDefinition(&schema.ToolInfo{Name: "none"})
	must(t, err)
	if _, err = ToEinoToolInfo(noArgs); err != nil {
		t.Fatal(err)
	}
	_, err = ToEinoToolInfo(as.ToolDefinition{Name: "empty", Parameters: []byte(`{"type":"object","required":[],"properties":{"list":{"type":"array","uniqueItems":false}}}`)})
	must(t, err)
	if defs, err := ToAgentScopeToolDefinitions(nil); err != nil || defs != nil {
		t.Fatal(defs, err)
	}
	if defs, err := ToAgentScopeToolDefinitions([]*schema.ToolInfo{}); err != nil || defs == nil || len(defs) != 0 {
		t.Fatal(defs, err)
	}
}

func TestResponseConversion(t *testing.T) {
	for _, reason := range []as.FinishReason{"", as.FinishReasonStop, as.FinishReasonLength, as.FinishReasonToolCall} {
		for _, usage := range []*as.Usage{nil, {PromptTokens: 2, CompletionTokens: 1, TotalTokens: 3}} {
			response := as.ModelResponse{Message: as.Message{Role: as.RoleAssistant, Content: "ok"}, FinishReason: reason, Usage: usage}
			einoResponse, err := ToEinoResponse(response)
			must(t, err)
			got, err := ToAgentScopeResponse(einoResponse)
			must(t, err)
			if !reflect.DeepEqual(response, got) {
				t.Fatalf("%+v != %+v", response, got)
			}
			if got.Usage != nil {
				got.Usage.TotalTokens = 9
				if usage.TotalTokens != 3 || einoResponse.ResponseMeta.Usage.TotalTokens != 3 {
					t.Fatal("aliased usage")
				}
			}
		}
	}
	for _, meta := range []*schema.ResponseMeta{{FinishReason: "other"}, {Usage: &schema.TokenUsage{TotalTokens: -1}}} {
		_, err := ToAgentScopeResponse(&schema.Message{Role: schema.Assistant, ResponseMeta: meta})
		requireError(t, err, ErrInvalidMetadata)
	}
	_, err := ToAgentScopeResponse(nil)
	requireError(t, err, ErrUnsupportedMessage)
}
