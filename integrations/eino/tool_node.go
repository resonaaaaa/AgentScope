package eino

import (
	"context"
	"fmt"
	"slices"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type ToolConfig struct{}

// ToolsNode schedules a fixed set of synchronous tools through Eino.
type ToolsNode struct {
	underlying  *compose.ToolsNode
	definitions []as.ToolDefinition
}

// Only expose the synchronous endpoint and the definition captured at construction.
type staticTool struct {
	tool.InvokableTool
	definition as.ToolDefinition
}

func (t *staticTool) Info(context.Context) (*schema.ToolInfo, error) {
	return ToEinoToolInfo(t.definition)
}

func NewToolsNode(tools []tool.BaseTool, _ ToolConfig) (*ToolsNode, error) {
	if len(tools) == 0 {
		return nil, as.ErrInvalidToolDefinition
	}
	ctx := context.Background()
	infos := make([]*schema.ToolInfo, len(tools))
	invokers := make([]tool.InvokableTool, len(tools))
	for i, t := range tools {
		inv, ok := t.(tool.InvokableTool)
		if !ok || nilComponent(inv) {
			return nil, fmt.Errorf("%w: tool %d requires an InvokableTool", as.ErrInvalidToolDefinition, i)
		}
		info, err := inv.Info(ctx)
		if err != nil {
			return nil, fmt.Errorf("tool %d: %w", i, err)
		}
		infos[i], invokers[i] = info, inv
	}
	defs, err := ToAgentScopeToolDefinitions(infos)
	if err != nil {
		return nil, err
	}
	static := make([]tool.BaseTool, len(defs))
	registries := make(map[string]*as.ToolRegistry)
	for i, def := range defs {
		static[i] = &staticTool{invokers[i], def}
		if rt, ok := invokers[i].(*registryTool); ok {
			registries[def.Name] = rt.registry
		}
	}
	node, err := compose.NewToolNode(ctx, &compose.ToolsNodeConfig{
		Tools:               static,
		ToolCallMiddlewares: []compose.ToolMiddleware{{Invokable: toolMiddleware(registries)}},
	})
	if err != nil {
		return nil, err
	}
	return &ToolsNode{node, defs}, nil
}

// ToolInfos returns fresh definitions for ChatModel.WithTools in registration order.
func (n *ToolsNode) ToolInfos() ([]*schema.ToolInfo, error) {
	infos := make([]*schema.ToolInfo, len(n.definitions))
	for i, d := range n.definitions {
		info, err := ToEinoToolInfo(d)
		if err != nil {
			return nil, err
		}
		infos[i] = info
	}
	return infos, nil
}

// Invoke forwards tool options but ignores dynamic tool lists and aliases.
func (n *ToolsNode) Invoke(ctx context.Context, msg *schema.Message, opts ...compose.ToolsNodeOption) ([]*schema.Message, error) {
	if _, ok := RunFromContext(ctx); !ok {
		return nil, ErrMissingRun
	}
	ref, ok := ModelCallRefFromMessage(msg)
	if !ok {
		return nil, as.ErrInvalidModelCallRef
	}
	if len(opts) > 0 {
		opts = append(slices.Clip(opts), compose.WithToolList(), compose.WithToolAliases(nil))
	}
	return n.underlying.Invoke(context.WithValue(ctx, modelRefKey, ref), msg, opts...)
}
