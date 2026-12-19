package eino

import (
	"context"
	"encoding/json"
	"unicode/utf8"

	"github.com/cloudwego/eino/compose"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

// The middleware is the sole recording boundary for both kinds of tool.
func toolMiddleware(registries map[string]*as.ToolRegistry) func(compose.InvokableToolEndpoint) compose.InvokableToolEndpoint {
	return func(next compose.InvokableToolEndpoint) compose.InvokableToolEndpoint {
		return func(ctx context.Context, in *compose.ToolInput) (*compose.ToolOutput, error) {
			run, ok := RunFromContext(ctx)
			if !ok {
				return nil, ErrMissingRun
			}
			ref, ok := ctx.Value(modelRefKey).(as.ModelCallRef)
			if !ok {
				return nil, as.ErrInvalidModelCallRef
			}
			call := as.ToolCall{ID: in.CallID, Name: in.Name, Arguments: json.RawMessage(in.Arguments)}
			registry := registries[in.Name]
			var exec as.ToolExecutor = registry
			if registry == nil {
				exec = nativeExecutor{next, *in}
			}
			execution, err := run.ExecuteTool(ctx, ref, call, exec)
			if err != nil {
				return nil, err
			}
			text, err := toolText(execution.Result, registry != nil)
			if err != nil {
				return nil, err
			}
			return &compose.ToolOutput{Result: text}, nil
		}
	}
}

type nativeExecutor struct {
	next  compose.InvokableToolEndpoint
	input compose.ToolInput
}

func (e nativeExecutor) Execute(ctx context.Context, req as.ToolCallRequest) (as.ToolResult, error) {
	e.input.Arguments = string(req.Arguments)
	out, err := e.next(ctx, &e.input)
	if err != nil {
		return as.ToolResult{}, err
	}
	if out == nil || !utf8.ValidString(out.Result) {
		return as.ToolResult{}, as.ErrInvalidToolResult
	}
	encoded, err := json.Marshal(out.Result)
	return as.ToolResult{Output: encoded}, err
}

// Registry outputs are JSON text. Native outputs are always JSON string literals.
func toolText(result as.ToolResult, registry bool) (string, error) {
	if result.Error != nil {
		data, err := json.Marshal(map[string]map[string]string{"error": {"code": result.Error.Code, "message": result.Error.Message}})
		return string(data), err
	}
	if registry {
		// Match the SDK event encoder so whitespace and HTML escaping cannot
		// change the next model request between Record and Replay.
		data, err := json.Marshal(result.Output)
		return string(data), err
	}
	var s *string
	if err := json.Unmarshal(result.Output, &s); err != nil || s == nil {
		return "", as.ErrInvalidToolResult
	}
	return *s, nil
}
