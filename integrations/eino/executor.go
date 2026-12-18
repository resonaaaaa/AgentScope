package eino

import (
	"context"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type modelExecutor struct{ underlying model.BaseChatModel }

func providerInput(req as.ModelRequest) ([]*schema.Message, []model.Option, error) {
	messages := make([]*schema.Message, len(req.Messages))
	for i, msg := range req.Messages {
		converted, err := ToEinoMessage(msg)
		if err != nil {
			return nil, nil, err
		}
		messages[i] = converted
	}
	opts, err := providerOptions(req)
	return messages, opts, err
}

func (e modelExecutor) Call(ctx context.Context, req as.ModelRequest) (as.ModelResponse, error) {
	messages, opts, err := providerInput(req)
	if err != nil {
		return as.ModelResponse{}, err
	}
	result, err := e.underlying.Generate(ctx, messages, opts...)
	if err != nil {
		return as.ModelResponse{}, err
	}
	return ToAgentScopeResponse(result)
}
