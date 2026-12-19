// Replace the existing Graph's chat component with the AgentScope adapter.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	integration "github.com/resonaaaaa/AgentScope/integrations/eino"
	"github.com/resonaaaaa/AgentScope/integrations/eino/examples/internal/sample"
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
	g := compose.NewGraph[[]*schema.Message, *schema.Message]()
	if err = g.AddChatModelNode("planner", adapter); err != nil {
		return err
	}
	if err = g.AddEdge(compose.START, "planner"); err != nil {
		return err
	}
	if err = g.AddEdge("planner", compose.END); err != nil {
		return err
	}
	graph, err := g.Compile(ctx)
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
	ctx = integration.ContextWithModelInvocationKey(integration.ContextWithRun(ctx, run), "planner/1")
	msg, err := graph.Invoke(ctx, []*schema.Message{schema.UserMessage(sample.Question)})
	if err != nil {
		return errors.Join(err, run.Finish(ctx, as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Code: "model", Message: "planner failed"}}))
	}
	for _, call := range msg.ToolCalls {
		fmt.Println(call.ID, call.Function.Name)
	}
	return run.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded})
}
