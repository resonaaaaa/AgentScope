package inspect_test

import (
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/analysis/inspect"
	"github.com/resonaaaaa/AgentScope/trace"
)

func TestIndependentOutcomes(t *testing.T) {
	tr := trace.Trace{Version: trace.Version, Outcome: &as.RunOutcome{Status: as.RunStatusSucceeded}, End: &trace.Position{Sequence: 8}, Steps: []trace.Step{
		{Kind: "tool", BusinessError: &as.ToolError{Code: "blocked"}, End: &trace.Position{Sequence: 4}},
		{Kind: "tool", Failure: &as.EventFailure{Stage: as.FailureStageToolExecution}, End: &trace.Position{Sequence: 6}},
		{Kind: "model", Start: trace.Position{Sequence: 7}},
	}}
	r := inspect.Describe(tr)
	if r.Status != "succeeded" || r.Complete || r.MissingRunEnd || r.Steps[0].Status != "business_error" || r.Steps[1].Status != "failed" || r.Steps[2].Status != "pending" {
		t.Fatal(r)
	}
}
