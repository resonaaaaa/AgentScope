// Tests terminal evidence, execution vs recording errors, text matching and exact JSON selection.
package evaluate

import (
	"encoding/json"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

func TestRunEvidence(t *testing.T) {
	tr := sample(t, "diff-baseline")
	set := compile(t,
		Rule{ID: "failed", Type: RunStatus, Expected: json.RawMessage(`"failed"`)},
		Rule{ID: "timeout", Type: RunErrorKind, Expected: json.RawMessage(`"timeout"`)},
		Rule{ID: "code", Type: RunErrorCode, Expected: json.RawMessage(`"context.deadline_exceeded"`)})
	fail, gap := AssertionFailed, InsufficientEvidence
	timeout := &recording.RecordedError{Kind: agentscope.ErrorKindTimeout, Code: "context.deadline_exceeded", Message: "context.deadline_exceeded"}
	tr.Steps[1].ToolOutput = nil
	tr.Steps[1].Error = timeout
	check(t, tr, set, fail, fail, fail)
	check(t, sample(t, "diff-candidate"), set, gap, gap, gap)
	tr.Run.Error, tr.Run.Output, tr.Run.Status = timeout, nil, recording.RunFailed
	check(t, tr, set, "", "", "")
	timeout.Code = ""
	check(t, tr, set, "", "", fail)
	output := compile(t, Rule{ID: "stock", Type: OutputContains, Expected: json.RawMessage(`"Stock"`)})
	check(t, tr, output, fail)
	tr.Run.Error = nil
	tr.Run.RecordingStatus = recording.RecordingFailed
	tr.Run.RecordingError = &recording.RecordedError{Kind: agentscope.ErrorKindRecording, Code: "context.deadline_exceeded", Message: "write failed"}
	check(t, tr, set, "", gap, gap)
	check(t, tr, output, gap)
	tr.Run.Status = recording.RunSucceeded
	tr.Run.Output = &agentscope.Message{Role: agentscope.RoleAssistant, Content: "Stock"}
	check(t, tr, output, "")
	check(t, tr, set, fail, fail, fail)
}

func TestOutputChecks(t *testing.T) {
	tr := sample(t, "snapshot-v1")
	set := compile(t,
		Rule{ID: "case", Type: OutputContains, Expected: json.RawMessage(`"Stock"`)},
		Rule{ID: "regex", Type: OutputRegex, Expected: json.RawMessage(`"^stock[0-9]+$"`)},
		Rule{ID: "json", Type: OutputJSON, Path: new(""), Expected: json.RawMessage("null")})
	fail := AssertionFailed
	tr.Run.Output.Content = ""
	check(t, tr, set, fail, fail, fail)
	tr.Run.Output.Content = "stock12"
	check(t, tr, set, fail, "", fail)
	for _, s := range []string{`Stock`, `{"Stock":1,"Stock":2}`, `"Stock" null`} {
		tr.Run.Output.Content = s
		result := check(t, tr, set, "", fail, fail)
		if result.Results[2].Issues[0].Actual != "invalid JSON" {
			t.Fatal("accepted ambiguous JSON", s)
		}
	}
}

func TestJSONPointerAndEquality(t *testing.T) {
	tr := sample(t, "snapshot-v1")
	tr.Run.Output.Content = `{"a/b":{"~":[null,1,9007199254740993]},"":true,"value":{"y":1e0,"x":[1,2]}}`
	for _, tc := range []struct {
		path, value string
		want        Reason
	}{
		{"/a~1b/~0/0", "null", ""}, {"/a~1b/~0/1", "1.0", ""}, {"/a~1b/~0/2", "9007199254740993", ""},
		{"/a~1b/~0/2", "9007199254740992", AssertionFailed}, {"/a~1b/~0/1", `"1"`, AssertionFailed},
		{"/a~1b/~0/3", "null", AssertionFailed}, {"/a~1b/~0/00", "null", AssertionFailed},
		{"/a~1b/~0/0/x", "null", AssertionFailed}, {"/absent", "null", AssertionFailed}, {"/", "true", ""},
		{"/value", `{"x":[1.0,2],"y":1}`, ""}, {"/value", `{"x":[2,1],"y":1}`, AssertionFailed},
	} {
		t.Run(tc.path+"="+tc.value, func(t *testing.T) {
			set := compile(t, Rule{ID: "json", Type: OutputJSON, Path: &tc.path, Expected: json.RawMessage(tc.value)})
			check(t, tr, set, tc.want)
		})
	}
}
