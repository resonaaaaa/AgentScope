package eino

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type registryTool struct {
	registry   *as.ToolRegistry
	definition as.ToolDefinition
}

// ToolsFromRegistry captures current definitions. Use NewToolsNode to record or replay calls.
func ToolsFromRegistry(registry *as.ToolRegistry) ([]tool.BaseTool, error) {
	if registry == nil {
		return nil, as.ErrInvalidToolDefinition
	}
	defs := registry.Definitions()
	tools := make([]tool.BaseTool, len(defs))
	for i, d := range defs {
		if _, err := ToEinoToolInfo(d); err != nil {
			return nil, err
		}
		tools[i] = &registryTool{registry, d}
	}
	return tools, nil
}

func (t *registryTool) Info(context.Context) (*schema.ToolInfo, error) {
	return ToEinoToolInfo(t.definition)
}

func (t *registryTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	result, err := t.registry.Execute(ctx, as.ToolCallRequest{Name: t.definition.Name, Arguments: json.RawMessage(args)})
	if err != nil {
		return "", err
	}
	return toolText(result, true)
}
