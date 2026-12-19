package main

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	integration "github.com/resonaaaaa/AgentScope/integrations/eino"
	"go.opentelemetry.io/otel/trace"
)

type backend struct{ count atomic.Int32 }

func (b *backend) check(ctx context.Context) error {
	b.count.Add(1)
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return errors.New("missing call context")
	}
	return ctx.Err()
}

func (b *backend) Execute(ctx context.Context, _ as.ToolCallRequest) (as.ToolResult, error) {
	return as.ToolResult{Output: []byte(`{"project":"AgentScope"}`)}, b.check(ctx)
}

func native(ctx context.Context, r *as.Run, b *backend) error {
	planner := as.ModelExecutorFunc(func(ctx context.Context, _ as.ModelRequest) (as.ModelResponse, error) {
		return as.ModelResponse{Message: as.Message{Role: as.RoleAssistant, ToolCalls: []as.ToolCall{{ID: "one", Name: "lookup", Arguments: []byte("{}")}}}, Usage: &as.Usage{PromptTokens: 4, CompletionTokens: 1, TotalTokens: 5}}, b.check(ctx)
	})
	resp, ref, err := r.ModelCall(ctx, as.ModelRequest{Model: "local"}, planner, as.ModelCallOptions{InvocationKey: "plan"})
	if err != nil {
		return err
	}
	if len(resp.Message.ToolCalls) != 1 {
		return errors.New("expected one declaration")
	}
	_, err = r.ExecuteTool(ctx, ref, resp.Message.ToolCalls[0], b)
	return err
}

func (b *backend) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) { return b, nil }
func (b *backend) Generate(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	return schema.AssistantMessage("", []schema.ToolCall{{ID: "one", Type: "function", Function: schema.FunctionCall{Name: "lookup", Arguments: "{}"}}}), b.check(ctx)
}
func (b *backend) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := b.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func einoExchange(ctx context.Context, r *as.Run, b *backend) error {
	registry := as.NewToolRegistry()
	if err := registry.Register(as.ToolDefinition{Name: "lookup", Description: "Look up project", Parameters: []byte(`{"type":"object","properties":{}}`)}, b); err != nil {
		return err
	}
	tools, err := integration.ToolsFromRegistry(registry)
	if err != nil {
		return err
	}
	node, err := integration.NewToolsNode(tools, integration.ToolConfig{})
	if err != nil {
		return err
	}
	infos, err := node.ToolInfos()
	if err != nil {
		return err
	}
	adapter, err := integration.NewChatModel(b, integration.Config{Model: "local"})
	if err != nil {
		return err
	}
	planner, err := adapter.WithTools(infos)
	if err != nil {
		return err
	}
	ctx = integration.ContextWithRun(ctx, r)
	msg, err := planner.Generate(integration.ContextWithModelInvocationKey(ctx, "plan"), []*schema.Message{schema.UserMessage("Look up project")})
	if err != nil {
		return err
	}
	replies, err := node.Invoke(ctx, msg)
	if err != nil {
		return err
	}
	if len(replies) != 1 {
		return errors.New("expected one reply")
	}
	return nil
}
