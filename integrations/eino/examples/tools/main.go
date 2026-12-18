package main

import (
	"context"
	"log"
	"os"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/integrations/eino/examples/research"
)

func main() {
	ctx := context.Background()
	node, err := research.Tools()
	if err != nil {
		log.Fatal(err)
	}
	agent, err := research.New(ctx, research.Mock{}, "mock", node)
	if err != nil {
		log.Fatal(err)
	}
	if _, err = agent.Run(ctx, as.ScopeConfig{Mode: as.ModeLive}, "", research.Question, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
