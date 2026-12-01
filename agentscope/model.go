package agentscope

import (
	"context"
)

// ModelRequest contains the inputs to one model call.
type ModelRequest struct {
	Model      string           `json:"model"`
	Messages   []Message        `json:"messages"`
	Tools      []ToolDefinition `json:"tools,omitempty"`
	Parameters ModelParameters  `json:"parameters"`
}

// ModelParameters controls generation. Nil numeric values use provider defaults.
type ModelParameters struct {
	Temperature *float64   `json:"temperature,omitempty"`
	TopP        *float64   `json:"top_p,omitempty"`
	MaxTokens   *int       `json:"max_tokens,omitempty"`
	ToolChoice  ToolChoice `json:"tool_choice,omitempty"`
}

// ToolChoice controls whether the model may call a tool.
type ToolChoice string

const (
	ToolChoiceNone     ToolChoice = "none"
	ToolChoiceAuto     ToolChoice = "auto"
	ToolChoiceRequired ToolChoice = "required"
)

// ModelResponse contains an assistant message and generation metadata.
type ModelResponse struct {
	Message      Message      `json:"message"`
	FinishReason FinishReason `json:"finish_reason"`
	Usage        *Usage       `json:"usage,omitempty"`
}

// FinishReason explains why the model stopped generating.
type FinishReason string

const (
	FinishReasonStop     FinishReason = "stop" // "stop" does not mean the agent stopped, it means the model stopped generating because it reached a stop sequence or the end of the message.
	FinishReasonToolCall FinishReason = "tool_calls"
	FinishReasonLength   FinishReason = "length"
)

// Usage records token counts reported by the provider.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Model generates a response to a model request.
type Model interface {
	Generate(ctx context.Context, request ModelRequest) (ModelResponse, error)
}
