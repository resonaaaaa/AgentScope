package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	integration "github.com/resonaaaaa/AgentScope/integrations/eino"
	"github.com/resonaaaaa/AgentScope/integrations/eino/examples/internal/sample"
	"io"
	"log"
)

func main() {
	if err := demo(context.Background()); err != nil {
		log.Fatal(err)
	}
}
func demo(ctx context.Context) (err error) {
	adapter, err := integration.NewChatModel(sample.Mock{}, integration.Config{Model: "mock"})
	if err != nil {
		return err
	}
	scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeLive})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, scope.Close()) }()
	run, err := scope.StartRun(ctx, as.RunOptions{})
	if err != nil {
		return err
	}
	defer func() {
		outcome := as.RunOutcome{Status: as.RunStatusSucceeded}
		if err != nil {
			outcome = as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Code: "stream", Message: "stream failed"}}
		}
		err = errors.Join(err, run.Finish(ctx, outcome))
	}()
	ctx = integration.ContextWithModelInvocationKey(integration.ContextWithRun(ctx, run), "planner/1")
	reader, err := adapter.Stream(ctx, []*schema.Message{schema.UserMessage(sample.Question)})
	if err != nil {
		return err
	}
	defer reader.Close()
	for {
		frame, err := reader.Recv()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		_, origin := integration.ModelCallRefFromMessage(frame)
		fmt.Printf("tool deltas=%d origin=%t\n", len(frame.ToolCalls), origin)
	}
}
