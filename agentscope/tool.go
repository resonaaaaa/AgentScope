package agentscope

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// ErrToolNotFound indicates that a tool name is not registered.
var ErrToolNotFound = errors.New("tool not found")

// ToolDefinition describes a tool visible to the model.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type ToolInvocationKey string
type ToolCallOrigin string

const (
	ToolCallOriginModel  ToolCallOrigin = "model"
	ToolCallOriginDirect ToolCallOrigin = "direct"
)

type ToolCallRequest struct {
	Name      string
	Arguments json.RawMessage
}

type ToolResult struct {
	Output json.RawMessage `json:",omitempty"`
	Error  *ToolError
}

type ToolError struct{ Code, Message string }

type ToolExecutionResult struct {
	CallID string
	Result ToolResult
}

type ToolExecutor interface {
	Execute(context.Context, ToolCallRequest) (ToolResult, error)
}

type ToolExecutorFunc func(context.Context, ToolCallRequest) (ToolResult, error)

func (f ToolExecutorFunc) Execute(ctx context.Context, c ToolCallRequest) (ToolResult, error) {
	return f(ctx, c)
}

func objectJSON(raw []byte) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && b[0] == '{' && json.Valid(b)
}

// ValidateToolArguments checks the JSON object contract used by tool calls.
func ValidateToolArguments(raw json.RawMessage) error {
	if !objectJSON(raw) {
		return ErrInvalidToolCall
	}
	return nil
}

func normalizeTool(v ToolResult, err error) (ToolResult, error) {
	if err != nil {
		return ToolResult{}, err
	}
	if v.Error != nil {
		if len(v.Output) != 0 || strings.TrimSpace(v.Error.Code) == "" || strings.TrimSpace(v.Error.Message) == "" {
			return ToolResult{}, ErrInvalidToolResult
		}
	} else if len(v.Output) == 0 {
		v.Output = json.RawMessage("null")
	} else if !json.Valid(v.Output) {
		return ToolResult{}, ErrInvalidToolResult
	}
	return copyToolResult(v), nil
}

func copyToolResult(v ToolResult) ToolResult {
	v.Output = slices.Clone(v.Output)
	if v.Error != nil {
		toolError := *v.Error
		v.Error = &toolError
	}
	return v
}
