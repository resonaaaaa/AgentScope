package diff

import (
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/trace"
	"testing"
)

func TestSemanticChanges(t *testing.T) {
	makeTrace := func(content, num string) trace.Trace {
		t := trace.Trace{Version: trace.Version, Options: &as.RunOptions{}, Start: trace.Position{Sequence: 1}, End: &trace.Position{Sequence: 6}, Outcome: &as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.JSONEvidence([]byte(num))}}
		for i, key := range []as.ModelInvocationKey{"a", "b"} {
			t.Steps = append(t.Steps, trace.Step{Kind: "model", ModelKey: key, Start: trace.Position{Sequence: uint64(2 + i*2)}, End: &trace.Position{Sequence: uint64(3 + i*2)}, Request: &as.ModelRequest{Messages: []as.Message{{Content: content}}}})
		}
		return t
	}
	d, err := Compare(makeTrace("left", "1"), makeTrace("right", "1.0"))
	if err != nil || d.ChangeCount() != 1 || d.FirstDivergence().Path != "request.messages[0]" {
		t.Fatal(d, err)
	}
	d, err = Compare(makeTrace("same", "9007199254740992"), makeTrace("same", "9007199254740993"))
	if err != nil || d.ChangeCount() != 1 || d.FirstDivergence().Path != "run.output" {
		t.Fatal(d, err)
	}
}
