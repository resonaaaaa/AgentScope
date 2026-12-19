package main

import (
	"context"
	"fmt"
	"log"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/integrations/eino/examples/internal/sample"
)

func main() {
	ctx := context.Background()
	_, answer, err := sample.Exchange(ctx, as.ScopeConfig{Mode: as.ModeLive}, "")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer)
}
