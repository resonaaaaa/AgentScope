// Tests actual starts, repeated violations, pending calls, absent tools and inclusive bounds.
package evaluate

import (
	"encoding/json"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

func TestActualToolStarts(t *testing.T) {
	set := compile(t,
		Rule{ID: "required", Type: ToolRequired, Tool: "lookup"},
		Rule{ID: "forbidden", Type: ToolForbidden, Tool: "lookup"},
		Rule{ID: "twice", Type: ToolCount, Tool: "lookup", Min: new(int64(2)), Max: new(int64(2))},
		Rule{ID: "once", Type: ToolCount, Tool: "lookup", Max: new(int64(1))},
		Rule{ID: "input", Type: ToolArguments, Tool: "lookup", Path: new("/id"), Expected: json.RawMessage("3")})
	tr := sample(t, "diff-baseline")
	tr.Steps[1].ToolOutput = nil
	tr.Steps[1].Error = &recording.RecordedError{Kind: agentscope.ErrorKindTool, Message: "lookup failed"}
	fail, gap := AssertionFailed, InsufficientEvidence
	pending := sample(t, "diff-candidate")
	for _, res := range []EvalResult{check(t, tr, set, "", fail, "", fail, fail), check(t, pending, set, "", fail, gap, fail, fail)} {
		for _, i := range []int{1, 4} {
			issues := res.Results[i].Issues
			if len(issues) != 2 || issues[0].Location.StartedSequence != 4 || issues[1].Location.StartedSequence != 6 {
				t.Fatalf("issues out of order: %+v", issues)
			}
		}
		if res.Results[3].Issues[0].Location.StartedSequence != 6 {
			t.Fatal("wrong first excess call")
		}
	}
	// Keep only the model's original request for lookup.
	tr.Steps = tr.Steps[:1]
	tr.Run.LastSequence = 4
	check(t, tr, set, fail, "", fail, "", fail)
	pending.Steps = pending.Steps[:1]
	pending.Run.LastSequence = 3
	check(t, pending, set, gap, gap, gap, gap, gap)
}

func TestMatchingPendingInputsNeedCoverage(t *testing.T) {
	tr := sample(t, "diff-candidate")
	tr.Steps[1].ToolInput = json.RawMessage(`{"id":1e0}`)
	set := compile(t, Rule{ID: "id", Type: ToolArguments, Tool: "lookup", Path: new(""), Expected: json.RawMessage(`{"id":1.0}`)})
	check(t, tr, set, InsufficientEvidence)
}
