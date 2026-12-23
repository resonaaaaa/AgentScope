// Package sample provides a deterministic one-tool exchange for the standalone examples.
package sample

import (
	"context"
	"errors"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	integration "github.com/resonaaaaa/AgentScope/integrations/eino"
)

const Question = "Look up the project name."

type Mock struct{}

func (Mock) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) { return Mock{}, nil }

func (m Mock) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	reader, err := m.Stream(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.ConcatMessageStream(reader)
}

func (Mock) Stream(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	index := 0
	return schema.StreamReaderFromArray([]*schema.Message{
		{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{ID: "one", Index: &index, Type: "function", Function: schema.FunctionCall{Name: "lookup", Arguments: "{"}}}},
		{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{Index: &index, Function: schema.FunctionCall{Arguments: "}"}}}, ResponseMeta: &schema.ResponseMeta{FinishReason: "tool_calls"}},
	}), nil
}

func Exchange(ctx context.Context, cfg as.ScopeConfig, source string) (id, answer string, err error) {
	var provider model.BaseChatModel
	if cfg.Mode != as.ModeReplay {
		provider = Mock{}
	}
	registry := as.NewToolRegistry()
	err = registry.Register(as.ToolDefinition{Name: "lookup", Description: "Look up project", Parameters: []byte(`{"type":"object","properties":{}}`)}, as.ToolExecutorFunc(func(context.Context, as.ToolCallRequest) (as.ToolResult, error) {
		if cfg.Mode == as.ModeReplay {
			return as.ToolResult{}, errors.New("unexpected real tool during replay")
		}
		return as.ToolResult{Output: []byte(`{"project":"AgentScope"}`)}, nil
	}))
	if err != nil {
		return "", "", err
	}
	tools, err := integration.ToolsFromRegistry(registry)
	if err != nil {
		return "", "", err
	}
	node, err := integration.NewToolsNode(tools, integration.ToolConfig{})
	if err != nil {
		return "", "", err
	}
	adapter, err := integration.NewChatModel(provider, integration.Config{Model: "mock"})
	if err != nil {
		return "", "", err
	}
	infos, err := node.ToolInfos()
	if err != nil {
		return "", "", err
	}
	planner, err := adapter.WithTools(infos)
	if err != nil {
		return "", "", err
	}
	scope, err := as.NewScope(cfg)
	if err != nil {
		return "", "", err
	}
	defer func() { err = errors.Join(err, scope.Close()) }()
	run, err := scope.StartRun(ctx, as.RunOptions{ReplaySourceRunID: source, AgentType: "sample", AgentVersion: "1", Input: as.TextEvidence(Question), Config: []byte("{}"), StrictReplay: cfg.Mode == as.ModeReplay})
	if err != nil {
		return "", "", err
	}
	defer func() {
		outcome := as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.TextEvidence(answer)}
		if err != nil {
			outcome = as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Kind: "agent", Code: "example", Message: "exchange failed"}}
		}
		err = errors.Join(err, run.Finish(ctx, outcome))
	}()
	ctx = integration.ContextWithRun(ctx, run)
	msg, err := planner.Generate(integration.ContextWithModelInvocationKey(ctx, "plan"), []*schema.Message{schema.UserMessage(Question)})
	if err != nil {
		return "", "", err
	}
	result, err := node.Invoke(ctx, msg)
	if err != nil {
		return "", "", err
	}
	if len(result) != 1 {
		return "", "", errors.New("expected one reply")
	}
	return run.ID(), result[0].Content, nil
}
