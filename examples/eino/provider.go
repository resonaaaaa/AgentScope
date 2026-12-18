package main

import (
	"context"
	"errors"
	"io"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	integration "github.com/resonaaaaa/AgentScope/integrations/eino"
	"github.com/resonaaaaa/AgentScope/provider/deepseek"
)

// remote exposes the repository's DeepSeek client as an Eino component.
// The demo uses only model name, messages and bound tool definitions.
type remote struct {
	adapter *deepseek.Adapter
	tools   []as.ToolDefinition
}

func newRemote(key, url string) (*remote, error) {
	if key == "" {
		return nil, errors.New("missing DEEPSEEK_API_KEY")
	}
	client, err := deepseek.NewClient(key, url, nil)
	if err != nil {
		return nil, err
	}
	adapter, err := deepseek.NewAdapter(client)
	if err != nil {
		return nil, err
	}
	return &remote{adapter: adapter}, nil
}
func (r remote) WithTools(infos []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	defs, err := integration.ToAgentScopeToolDefinitions(infos)
	if err != nil {
		return nil, err
	}
	r.tools = defs
	return &r, nil
}
func (r remote) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	reader, err := r.Stream(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.ConcatMessageStream(reader)
}
func (r remote) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	messages, err := integration.ToAgentScopeMessages(msgs)
	if err != nil {
		return nil, err
	}
	options := model.GetCommonOptions(nil, opts...)
	if options.Model == nil {
		return nil, as.ErrInvalidConfig
	}
	stream, err := r.adapter.GenerateStream(ctx, as.ModelRequest{Model: *options.Model, Messages: messages, Tools: r.tools})
	if err != nil {
		return nil, err
	}
	reader, writer := schema.Pipe[*schema.Message](0)
	go func() {
		defer writer.Close()
		defer stream.Close()
		for {
			chunk, err := stream.Recv()
			if err == io.EOF {
				return
			}
			if err != nil {
				writer.Send(nil, err)
				return
			}
			msg := &schema.Message{Role: schema.Assistant, Content: chunk.Delta.Content}
			for _, d := range chunk.Delta.ToolCalls {
				msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{Index: &d.Index, ID: d.ID, Type: "function", Function: schema.FunctionCall{Name: d.Name, Arguments: d.ArgumentsDelta}})
			}
			if chunk.Usage != nil || chunk.FinishReason != nil {
				msg.ResponseMeta = &schema.ResponseMeta{}
				if chunk.FinishReason != nil {
					msg.ResponseMeta.FinishReason = string(*chunk.FinishReason)
				}
				if u := chunk.Usage; u != nil {
					msg.ResponseMeta.Usage = &schema.TokenUsage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens}
				}
			}
			if writer.Send(msg, nil) {
				return
			}
		}
	}()
	return reader, nil
}
