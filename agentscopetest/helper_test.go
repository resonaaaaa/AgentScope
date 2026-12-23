package agentscopetest

import (
	"context"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"testing"
)

func TestStrictReplay(t *testing.T) {
	calls := 0
	c := Case{ID: "agent", Options: as.RunOptions{Input: as.TextEvidence(""), AgentType: "test", AgentVersion: "1", Config: []byte("{}")}}
	c.Execute = func(ctx context.Context, r *as.Run) as.RunOutcome {
		_, _, err := r.ModelCall(ctx, as.ModelRequest{}, as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
			calls++
			return as.ModelResponse{}, nil
		}), as.ModelCallOptions{InvocationKey: "one"})
		if err != nil {
			t.Fatal(err)
		}
		return as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.TextEvidence("actual")}
	}
	source, result, err := RecordCase(t.Context(), c)
	RequirePass(t, result, err)
	result, err = ReplayCase(t.Context(), c, source)
	RequirePass(t, result, err)
	c.Options.Input = as.TextEvidence("different")
	result, err = ReplayCase(t.Context(), c, source)
	if err != nil || result.Passed() || result.Replay.Field != "input" || calls != 1 {
		t.Fatal(err, result, calls)
	}
}
