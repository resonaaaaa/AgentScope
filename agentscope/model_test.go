// Test coverage:
// - JSON round trips for Message, ModelRequest, and ModelResponse.
// - Model interface behavior and unset model parameters.
package agentscope

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// TestCoreTypesJSONRoundTrip verifies that the core types can be marshaled to JSON and unmarshaled back without loss of information.
func TestCoreTypesJSONRoundTrip(t *testing.T) {
	message := Message{
		Role: RoleAssistant,
		ToolCalls: []ToolCall{{
			ID:        "call_1",
			Name:      "get_product_info",
			Arguments: json.RawMessage(`{"product_id":"P1001"}`),
		}},
	}

	t.Run("Message", func(t *testing.T) {
		assertJSONRoundTrip(t, message, &Message{}, `{"role":"assistant","tool_calls":[{"id":"call_1","name":"get_product_info","arguments":{"product_id":"P1001"}}]}`)
	})

	t.Run("ModelRequest", func(t *testing.T) {
		zero := 0.0
		maxTokens := 128
		request := ModelRequest{
			Model: "deepseek-flash",
			Messages: []Message{
				{Role: RoleUser, Content: "Check P1001"},
				message,
				{Role: RoleTool, Content: "approved", ToolCallID: "call_1"},
			},
			Tools: []ToolDefinition{{
				Name:        "get_product_info",
				Description: "Read product information",
				Parameters:  json.RawMessage(`{"type":"object"}`),
			}},
			Parameters: ModelParameters{Temperature: &zero, MaxTokens: &maxTokens, ToolChoice: ToolChoiceAuto},
		}
		assertJSONRoundTrip(t, request, &ModelRequest{}, `{"model":"deepseek-flash","messages":[{"role":"user","content":"Check P1001"},{"role":"assistant","tool_calls":[{"id":"call_1","name":"get_product_info","arguments":{"product_id":"P1001"}}]},{"role":"tool","content":"approved","tool_call_id":"call_1"}],"tools":[{"name":"get_product_info","description":"Read product information","parameters":{"type":"object"}}],"parameters":{"temperature":0,"max_tokens":128,"tool_choice":"auto"}}`)
	})

	t.Run("ModelResponse", func(t *testing.T) {
		response := ModelResponse{
			Message:      message,
			FinishReason: FinishReasonToolCall,
			Usage:        &Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		}
		assertJSONRoundTrip(t, response, &ModelResponse{}, `{"message":{"role":"assistant","tool_calls":[{"id":"call_1","name":"get_product_info","arguments":{"product_id":"P1001"}}]},"finish_reason":"tool_calls","usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`)
	})
}

// assertJSONRoundTrip checks that marshaling and unmarshaling a value produces the same value, and that the marshaled JSON matches the expected string.
func assertJSONRoundTrip(t *testing.T, original, decoded any, wantJSON string) {
	t.Helper()
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var gotValue, wantValue any
	if err := json.Unmarshal(data, &gotValue); err != nil {
		t.Fatalf("decode marshaled JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(wantJSON), &wantValue); err != nil {
		t.Fatalf("decode expected JSON: %v", err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Errorf("JSON = %s; want %s", data, wantJSON)
	}
	if err := json.Unmarshal(data, decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(reflect.ValueOf(decoded).Elem().Interface(), original) {
		t.Errorf("round trip = %+v; want %+v", decoded, original)
	}
}

// ===========================

// stubModel is a Model implementation that always returns the same response.
type stubModel struct{ response ModelResponse }

func (m stubModel) Generate(context.Context, ModelRequest) (ModelResponse, error) {
	return m.response, nil
}

// TestModelInterfaceImplementation	verifies that a Model implementation satisfies the contract of returning an assistant message.
func TestModelInterfaceImplementation(t *testing.T) {
	var model Model = stubModel{response: ModelResponse{Message: Message{Role: RoleAssistant, Content: "done"}}}
	response, err := model.Generate(context.Background(), ModelRequest{Model: "test"})
	if err != nil || response.Message.Content != "done" {
		t.Fatalf("Generate() = %+v, %v; want assistant response", response, err)
	}
	if response.Message.Role != RoleAssistant {
		t.Errorf("Generate() role = %s; want %s", response.Message.Role, RoleAssistant)
	}
}

// ===========================
func TestNilModelParameters(t *testing.T) {
	request := ModelRequest{
		Model:      "test-model",
		Messages:   []Message{{Role: RoleUser, Content: "Hello"}},
		Parameters: ModelParameters{}, // All fields are nil
	}

	data, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var decoded ModelRequest
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if decoded.Parameters.Temperature != nil || decoded.Parameters.TopP != nil || decoded.Parameters.MaxTokens != nil || decoded.Parameters.ToolChoice != "" {
		t.Errorf("Decoded parameters = %+v; want all nil or default values", decoded.Parameters)
	}
}
