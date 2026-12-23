package evaluate

import (
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/trace"
)

func TestInterruptedUsage(t *testing.T) {
	tr := trace.Trace{Version: trace.Version, End: &trace.Position{Sequence: 9}, Steps: []trace.Step{
		{Kind: "model", Start: trace.Position{Sequence: 2}, End: &trace.Position{Sequence: 4}, Frames: []trace.Frame{{Position: trace.Position{Sequence: 3}, Chunk: as.Chunk{Usage: &as.Usage{TotalTokens: 80}}}}, Response: &as.ModelResponse{Usage: &as.Usage{TotalTokens: 80}}},
		{Kind: "model", Start: trace.Position{Sequence: 5}, Frames: []trace.Frame{{Position: trace.Position{Sequence: 6}, Chunk: as.Chunk{Usage: &as.Usage{TotalTokens: 30}}}}},
	}}
	u := tr.Usage()
	if u.Confirmed != 80 || u.Observed != 30 || u.Missing != 1 || u.Calls[0].FinalAt != 4 || u.Calls[1].FrameAt != 6 {
		t.Fatal(u)
	}
	for max, want := range map[int64]string{70: "failed", 100: "insufficient_evidence"} {
		got := CheckBudget(tr, Budget{MaxTokens: &max})
		if got.Status != want {
			t.Fatal(got)
		}
	}
	tr.Steps = tr.Steps[:1]
	tr.Steps[0].Response.Usage.TotalTokens = 0
	max := int64(0)
	if got := CheckBudget(tr, Budget{MaxTokens: &max}); got.Status != "passed" || !got.Usage.Calls[0].Conflict {
		t.Fatal(got)
	}
	tr.End = nil
	if got := CheckBudget(tr, Budget{MaxTokens: &max}); got.Status != "insufficient_evidence" {
		t.Fatal(got)
	}
	if (trace.Trace{}).Usage().Status != "unavailable" {
		t.Fatal("absent usage")
	}
}
