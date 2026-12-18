package eino

import (
	"context"

	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type contextKey uint8

const (
	runKey contextKey = iota
	invocationKey
	modelRefKey
)

func ContextWithRun(ctx context.Context, run *as.Run) context.Context {
	return context.WithValue(ctx, runKey, run)
}

func RunFromContext(ctx context.Context) (*as.Run, bool) {
	if ctx == nil {
		return nil, false
	}
	run, ok := ctx.Value(runKey).(*as.Run)
	return run, ok && run != nil
}

func ContextWithModelInvocationKey(ctx context.Context, key as.ModelInvocationKey) context.Context {
	return context.WithValue(ctx, invocationKey, key)
}

func ModelInvocationKeyFromContext(ctx context.Context) (as.ModelInvocationKey, bool) {
	if ctx == nil {
		return "", false
	}
	key, ok := ctx.Value(invocationKey).(as.ModelInvocationKey)
	return key, ok
}
