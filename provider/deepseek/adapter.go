package deepseek

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

// toDeepSeekRequest converts an AgentScope ModelRequest to a DeepSeek request.
func toDeepSeekRequest(request agentscope.ModelRequest) (deepSeekRequest, error) {
	if !validName(request.Model) {
		return deepSeekRequest{}, fmt.Errorf("invalid model name")
	}
	if len(request.Messages) == 0 {
		return deepSeekRequest{}, fmt.Errorf("model request has no messages")
	}
	choice := request.Parameters.ToolChoice
	switch choice {
	case "", agentscope.ToolChoiceNone, agentscope.ToolChoiceAuto, agentscope.ToolChoiceRequired:
	default:
		return deepSeekRequest{}, fmt.Errorf("unsupported tool choice %q", choice)
	}

	result := deepSeekRequest{
		Model:       request.Model,
		ToolChoice:  string(choice),
		Temperature: request.Parameters.Temperature,
		TopP:        request.Parameters.TopP,
		MaxTokens:   request.Parameters.MaxTokens,
		Thinking:    deepSeekThinking{Type: "disabled"},
		Stream:      false,
	}
	for i, message := range request.Messages {
		converted := deepSeekMessage{Role: string(message.Role)}
		switch message.Role {
		case agentscope.RoleSystem, agentscope.RoleUser:
			if message.ToolCallID != "" || len(message.ToolCalls) != 0 {
				return deepSeekRequest{}, fmt.Errorf("message %d has tool fields for role %q", i, message.Role)
			}
			converted.Content = &message.Content
		case agentscope.RoleTool:
			if message.ToolCallID == "" || len(message.ToolCalls) != 0 {
				return deepSeekRequest{}, fmt.Errorf("message %d has invalid tool fields", i)
			}
			converted.Content = &message.Content
			converted.ToolCallID = message.ToolCallID
		case agentscope.RoleAssistant:
			if message.ToolCallID != "" {
				return deepSeekRequest{}, fmt.Errorf("message %d has an unexpected tool call ID", i)
			}
			if message.Content != "" || len(message.ToolCalls) == 0 {
				converted.Content = &message.Content
			}
			for j, call := range message.ToolCalls {
				if call.ID == "" || !validName(call.Name) || !isJSONObject(call.Arguments) {
					return deepSeekRequest{}, fmt.Errorf("message %d tool call %d is invalid", i, j)
				}
				converted.ToolCalls = append(converted.ToolCalls, deepSeekToolCall{
					ID: call.ID, Type: "function",
					Function: deepSeekCallFunction{Name: call.Name, Arguments: string(call.Arguments)},
				})
			}
		default:
			return deepSeekRequest{}, fmt.Errorf("message %d has unsupported role %q", i, message.Role)
		}
		result.Messages = append(result.Messages, converted)
	}
	for i, tool := range request.Tools {
		if !validName(tool.Name) || !isJSONObject(tool.Parameters) {
			return deepSeekRequest{}, fmt.Errorf("tool definition %d is invalid", i)
		}
		result.Tools = append(result.Tools, deepSeekTool{
			Type: "function",
			Function: deepSeekFunction{
				Name: tool.Name, Description: tool.Description,
				Parameters: append(json.RawMessage(nil), tool.Parameters...),
			},
		})
	}
	return result, nil
}

// toDeepSeekResponse converts a DeepSeek response to an AgentScope ModelResponse.
func toDeepSeekResponse(response deepSeekResponse) (agentscope.ModelResponse, error) {
	if len(response.Choices) != 1 {
		return agentscope.ModelResponse{}, fmt.Errorf("expected one DeepSeek choice, got %d", len(response.Choices))
	}
	choice := response.Choices[0]
	if choice.Message.Role != string(agentscope.RoleAssistant) {
		return agentscope.ModelResponse{}, fmt.Errorf("DeepSeek returned unsupported role %q", choice.Message.Role)
	}
	var reason agentscope.FinishReason
	switch choice.FinishReason {
	case string(agentscope.FinishReasonStop):
		// If there are pending tool calls, DeepSeek should have returned a tool call finish reason instead of stop.
		if len(choice.Message.ToolCalls) != 0 {
			return agentscope.ModelResponse{}, fmt.Errorf("DeepSeek stopped with pending tool calls")
		}
		reason = agentscope.FinishReasonStop
	case string(agentscope.FinishReasonToolCall):
		if len(choice.Message.ToolCalls) == 0 {
			return agentscope.ModelResponse{}, fmt.Errorf("DeepSeek tool call finish reason but no tool calls")
		}
		reason = agentscope.FinishReasonToolCall
	case string(agentscope.FinishReasonLength):
		if len(choice.Message.ToolCalls) != 0 {
			return agentscope.ModelResponse{}, fmt.Errorf("DeepSeek reached max length with incomplete tool calls")
		}
		reason = agentscope.FinishReasonLength
	default:
		return agentscope.ModelResponse{}, fmt.Errorf("unsupported DeepSeek finish reason %q", choice.FinishReason)
	}
	if choice.Message.ToolCallID != "" {
		return agentscope.ModelResponse{}, fmt.Errorf("DeepSeek assistant message has a tool call ID")
	}
	if choice.Message.ReasoningContent != nil && *choice.Message.ReasoningContent != "" {
		return agentscope.ModelResponse{}, fmt.Errorf("DeepSeek returned unsupported reasoning_content")
	}
	message := agentscope.Message{Role: agentscope.RoleAssistant}
	if choice.Message.Content != nil {
		message.Content = *choice.Message.Content
	}
	for i, call := range choice.Message.ToolCalls {
		if call.Type != "function" || call.ID == "" || !validName(call.Function.Name) || !isJSONObject([]byte(call.Function.Arguments)) {
			return agentscope.ModelResponse{}, fmt.Errorf("DeepSeek tool call %d is invalid", i)
		}
		message.ToolCalls = append(message.ToolCalls, agentscope.ToolCall{
			ID: call.ID, Name: call.Function.Name,
			Arguments: json.RawMessage(call.Function.Arguments),
		})
	}
	result := agentscope.ModelResponse{Message: message, FinishReason: reason}
	if response.Usage != nil {
		result.Usage = &agentscope.Usage{
			PromptTokens:     response.Usage.PromptTokens,
			CompletionTokens: response.Usage.CompletionTokens,
			TotalTokens:      response.Usage.TotalTokens,
		}
	}
	return result, nil
}

// isJSONObject accepts only a complete JSON object, including an empty one.
func isJSONObject(data []byte) bool {
	data = bytes.TrimSpace(data)
	return len(data) > 0 && data[0] == '{' && json.Valid(data)
}

func validName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name
}

// Adapter implements agentscope.ModelExecutor using the DeepSeek Chat Completions API.
type Adapter struct {
	client *Client
}

var _ agentscope.ModelExecutor = (*Adapter)(nil)

// NewAdapter wraps a DeepSeek client as an agentscope.ModelExecutor.
func NewAdapter(client *Client) (*Adapter, error) {
	if client == nil {
		return nil, errors.New("DeepSeek client is nil")
	}
	return &Adapter{client: client}, nil
}

// Call converts a model request, calls DeepSeek, and converts its response.
func (a *Adapter) Call(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	if a == nil || a.client == nil {
		return agentscope.ModelResponse{}, errors.New("DeepSeek adapter has no client")
	}
	deepSeekRequest, err := toDeepSeekRequest(request)
	if err != nil {
		return agentscope.ModelResponse{}, fmt.Errorf("convert DeepSeek request: %w", err)
	}
	deepSeekResponse, err := a.client.createChatCompletion(ctx, deepSeekRequest)
	if err != nil {
		return agentscope.ModelResponse{}, fmt.Errorf("call DeepSeek: %w", err)
	}
	response, err := toDeepSeekResponse(deepSeekResponse)
	if err != nil {
		return agentscope.ModelResponse{}, fmt.Errorf("convert DeepSeek response: %w", err)
	}
	return response, nil
}
