package deepseek

import "encoding/json"

// deepSeekRequest is a non-streaming Chat Completions request.
type deepSeekRequest struct {
	Model       string            `json:"model"`
	Messages    []deepSeekMessage `json:"messages"`
	Tools       []deepSeekTool    `json:"tools,omitempty"`
	ToolChoice  string            `json:"tool_choice,omitempty"`
	Temperature *float64          `json:"temperature,omitempty"`
	TopP        *float64          `json:"top_p,omitempty"`
	MaxTokens   *int              `json:"max_tokens,omitempty"`
	Thinking    deepSeekThinking  `json:"thinking"`
	Stream      bool              `json:"stream"`
}

type deepSeekThinking struct {
	Type string `json:"type"`
}

type deepSeekMessage struct {
	Role             string             `json:"role"`
	Content          *string            `json:"content"`
	ReasoningContent *string            `json:"reasoning_content,omitempty"`
	ToolCallID       string             `json:"tool_call_id,omitempty"`
	ToolCalls        []deepSeekToolCall `json:"tool_calls,omitempty"`
}

type deepSeekTool struct {
	Type     string           `json:"type"`
	Function deepSeekFunction `json:"function"`
}

type deepSeekFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type deepSeekToolCall struct {
	ID       string               `json:"id"`
	Type     string               `json:"type"`
	Function deepSeekCallFunction `json:"function"`
}

type deepSeekCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// deepSeekResponse is a Chat Completions response.
type deepSeekResponse struct {
	Choices []deepSeekChoice `json:"choices"`
	Usage   *deepSeekUsage   `json:"usage,omitempty"`
}

type deepSeekChoice struct {
	Message      deepSeekMessage `json:"message"`
	FinishReason string          `json:"finish_reason"`
}

type deepSeekUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}
