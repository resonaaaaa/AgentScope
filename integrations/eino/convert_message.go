package eino

import (
	"fmt"

	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

const modelOriginKey = "agentscope.eino.model_origin.v1"

// ModelCallRefFromMessage returns the runtime reference attached after a successful Generate.
func ModelCallRefFromMessage(msg *schema.Message) (as.ModelCallRef, bool) {
	if msg == nil || msg.Role != schema.Assistant {
		return as.ModelCallRef{}, false
	}
	ref, ok := msg.Extra[modelOriginKey].(as.ModelCallRef)
	return ref, ok && ref.ID() != ""
}

func ToAgentScopeMessage(msg *schema.Message) (as.Message, error) {
	if msg == nil {
		return as.Message{}, fmt.Errorf("%w: %w: nil message", ErrConversion, ErrUnsupportedMessage)
	}
	switch msg.Role {
	case schema.System, schema.User, schema.Assistant, schema.Tool:
	default:
		return as.Message{}, fmt.Errorf("%w: %w: role %q", ErrConversion, ErrUnsupportedMessage, msg.Role)
	}
	if len(msg.MultiContent) != 0 || len(msg.UserInputMultiContent) != 0 || len(msg.AssistantGenMultiContent) != 0 || msg.ReasoningContent != "" {
		return as.Message{}, fmt.Errorf("%w: %w", ErrConversion, ErrUnsupportedContent)
	}
	// Eino adds a redundant ToolName to tool replies. The SDK links them by ID.
	if msg.Name != "" || (msg.ToolName != "" && (msg.Role != schema.Tool || msg.ToolCallID == "")) {
		return as.Message{}, fmt.Errorf("%w: %w: message name", ErrConversion, ErrUnsupportedMessage)
	}
	for key := range msg.Extra {
		if key != modelOriginKey {
			return as.Message{}, fmt.Errorf("%w: %w: Extra %q", ErrConversion, ErrUnsupportedMessage, key)
		}
	}
	result := as.Message{Role: as.Role(msg.Role), Content: msg.Content, ToolCallID: msg.ToolCallID}
	if msg.ToolCalls != nil {
		result.ToolCalls = make([]as.ToolCall, 0, len(msg.ToolCalls))
	}
	for i, call := range msg.ToolCalls {
		converted, err := ToAgentScopeToolCall(call)
		if err != nil {
			return as.Message{}, fmt.Errorf("tool call %d: %w", i, err)
		}
		result.ToolCalls = append(result.ToolCalls, converted)
	}
	return result, nil
}

func ToEinoMessage(msg as.Message) (*schema.Message, error) {
	switch msg.Role {
	case as.RoleSystem, as.RoleUser, as.RoleAssistant, as.RoleTool:
	default:
		return nil, fmt.Errorf("%w: %w: role %q", ErrConversion, ErrUnsupportedMessage, msg.Role)
	}
	result := &schema.Message{Role: schema.RoleType(msg.Role), Content: msg.Content, ToolCallID: msg.ToolCallID}
	if msg.ToolCalls != nil {
		result.ToolCalls = make([]schema.ToolCall, 0, len(msg.ToolCalls))
	}
	for i, call := range msg.ToolCalls {
		converted, err := ToEinoToolCall(call)
		if err != nil {
			return nil, fmt.Errorf("tool call %d: %w", i, err)
		}
		result.ToolCalls = append(result.ToolCalls, converted)
	}
	return result, nil
}

func ToAgentScopeMessages(messages []*schema.Message) ([]as.Message, error) {
	if messages == nil {
		return nil, nil
	}
	result := make([]as.Message, len(messages))
	for i, msg := range messages {
		converted, err := ToAgentScopeMessage(msg)
		if err != nil {
			return nil, fmt.Errorf("message %d: %w", i, err)
		}
		result[i] = converted
	}
	return result, nil
}
