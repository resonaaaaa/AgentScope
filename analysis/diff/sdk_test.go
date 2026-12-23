package diff

import (
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/trace"
	"testing"
)

func TestStableOrigins(t *testing.T) {
	parent := func(id, key string, n uint64) trace.Step {
		return trace.Step{Kind: "model", CallID: id, ModelKey: as.ModelInvocationKey(key), Start: trace.Position{Sequence: n}, End: &trace.Position{Sequence: n + 2}, Response: &as.ModelResponse{Message: as.Message{ToolCalls: []as.ToolCall{{ID: "call_1", Name: "f", Arguments: []byte("{}")}}}}}
	}
	tool := func(id string, n uint64) trace.Step {
		return trace.Step{Kind: "tool", SourceModelCallID: id, ToolCallID: "call_1", Name: "f", Origin: as.ToolCallOriginModel, Start: trace.Position{Sequence: n}, End: &trace.Position{Sequence: 15 - n}, Arguments: []byte("{}"), DeclarationIndex: new(int)}
	}
	a := trace.Trace{Version: trace.Version, RunID: "same", Steps: []trace.Step{parent("a", "first", 2), parent("b", "second", 3), tool("b", 6), tool("a", 7)}}
	b := trace.Trace{Version: trace.Version, RunID: "same", Steps: []trace.Step{parent("y", "second", 2), parent("x", "first", 3), tool("x", 6), tool("y", 7)}}
	pairs := Align(a, b)
	if len(pairs) != 4 || pairs[2].Right != 7 || pairs[3].Right != 6 || !pairs[2].Reordered {
		t.Fatal(pairs)
	}
	b.Steps[3].ToolCallID = "regen"
	b.Steps[0].Response.Message.ToolCalls[0].ID = "regen"
	if p := Align(a, b)[2]; p.Match != "candidate" || p.Right != 7 {
		t.Fatal(p)
	}
	b.Steps[0].Response.Message.ToolCalls = append(b.Steps[0].Response.Message.ToolCalls, as.ToolCall{ID: "another", Name: "f", Arguments: []byte("{}")})
	if p := Align(a, b)[2]; p.Match != "ambiguous" || p.Right != 0 {
		t.Fatal(p)
	}
	b.Version = 1
	if p := Align(a, b)[0]; p.Match != "unknown" {
		t.Fatal(p)
	}
}
