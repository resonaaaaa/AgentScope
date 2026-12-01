// Test coverage:
// - Rejection of invalid JSON in tool call arguments.
// - JSON encoding of an assistant message with no tool calls.
package agentscope

import (
	"encoding/json"
	"testing"
)

func TestInvalidRawMessage(t *testing.T) {
	call := ToolCall{
		ID:        "call_1",
		Name:      "get_product_info",
		Arguments: json.RawMessage(`{"product_id":`),
	}

	_, err := json.Marshal(call)
	if err == nil {
		t.Fatal("expected error for invalid JSON arguments")
	}
}

func TestEmptyToolCalls(t *testing.T) {
	message := Message{
		Role:      RoleAssistant,
		ToolCalls: []ToolCall{},
	}

	_, err := json.Marshal(message)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if len(message.ToolCalls) != 0 {
		t.Fatalf("expected empty ToolCalls, got %v", message.ToolCalls)
	}
}
