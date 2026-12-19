package eino

import (
	"context"

	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type InvocationKeyResolver func(context.Context, []*schema.Message) (as.ModelInvocationKey, error)

type Config struct {
	Model                 string
	Temperature           *float64
	TopP                  *float64
	MaxTokens             *int
	InvocationKeyResolver InvocationKeyResolver
}

func clonePtr[T any](v *T) *T {
	if v == nil {
		return nil
	}
	copy := *v
	return &copy
}

func (c Config) clone() Config {
	c.Temperature = clonePtr(c.Temperature)
	c.TopP = clonePtr(c.TopP)
	c.MaxTokens = clonePtr(c.MaxTokens)
	return c
}
