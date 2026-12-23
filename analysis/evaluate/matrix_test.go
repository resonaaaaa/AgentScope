package evaluate

import (
	"encoding/json"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/trace"
	"testing"
)

func TestRuleMatrix(t *testing.T) {
	j := func(v string) json.RawMessage { return json.RawMessage(v) }
	end := &trace.Position{Sequence: 8}
	base := trace.Trace{Version: trace.Version, RunID: "case", Start: trace.Position{Sequence: 1}, End: end, Outcome: &as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.JSONEvidence(j(`{"x":1}`))}, Steps: []trace.Step{
		{Kind: "model", Start: trace.Position{Sequence: 2}, End: &trace.Position{Sequence: 3}, Response: &as.ModelResponse{Message: as.Message{Content: "not the final answer"}, Usage: &as.Usage{TotalTokens: 101}}},
		{Kind: "tool", Name: "lookup", Start: trace.Position{Sequence: 4}, End: &trace.Position{Sequence: 5}, Arguments: j(`{"x":1}`)},
	}}
	for _, tc := range []struct{ ok, bad Rule }{
		{Rule{Type: RunStatus, Expected: j(`"succeeded"`)}, Rule{Expected: j(`"failed"`)}},
		{Rule{Type: RunErrorKind, Expected: j(`"agent"`)}, Rule{Expected: j(`"tool"`)}},
		{Rule{Type: RunErrorCode, Expected: j(`"code"`)}, Rule{Expected: j(`"other"`)}},
		{Rule{Type: OutputContains, Expected: j(`"x"`)}, Rule{Expected: j(`"not the final answer"`)}},
		{Rule{Type: OutputRegex, Expected: j(`"x.*1"`)}, Rule{Expected: j(`"y"`)}},
		{Rule{Type: OutputJSON, Path: new("/x"), Expected: j("1.0")}, Rule{Path: new("/x"), Expected: j("2")}},
		{Rule{Type: ToolRequired, Tool: "lookup"}, Rule{Tool: "missing"}},
		{Rule{Type: ToolForbidden, Tool: "missing"}, Rule{Tool: "lookup"}},
		{Rule{Type: ToolCount, Tool: "lookup", Max: new(int64(1))}, Rule{Tool: "lookup", Max: new(int64(0))}},
		{Rule{Type: ToolArguments, Tool: "lookup", Path: new("/x"), Expected: j("1e0")}, Rule{Tool: "lookup", Path: new("/x"), Expected: j("2")}},
		{Rule{Type: BudgetModelCalls, Max: new(int64(1))}, Rule{Max: new(int64(0))}},
		{Rule{Type: BudgetTotalTokens, Max: new(int64(101))}, Rule{Max: new(int64(100))}},
		{Rule{Type: BudgetTools, Max: new(int64(1))}, Rule{Max: new(int64(0))}},
	} {
		tc.bad.Type = tc.ok.Type
		tc.ok.ID = "pass"
		tc.bad.ID = "fail"
		tr := base
		if tc.ok.Type == RunErrorKind || tc.ok.Type == RunErrorCode {
			tr.Outcome = &as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Kind: "agent", Code: "code", Message: "failed"}}
		}
		set, err := Compile([]Rule{tc.ok, tc.bad})
		if err != nil {
			t.Fatal(err)
		}
		v, err := Evaluate(tr, set)
		if err != nil || !v.Results[0].Passed() || v.Results[1].Passed() || v.Results[1].Issues[0].Reason != AssertionFailed {
			t.Fatal(tc.ok.Type, v, err)
		}
		if _, err := Compile([]Rule{{ID: "invalid", Type: tc.ok.Type}}); err == nil {
			t.Fatal("accepted incomplete rule", tc.ok.Type)
		}
		tr.End = nil
		tr.Outcome = nil
		tr.Steps = nil
		v, err = Evaluate(tr, set)
		if err != nil || v.Results[0].Passed() || v.Results[0].Issues[0].Reason != InsufficientEvidence {
			t.Fatal(tc.ok.Type, v, err)
		}
	}
}
func TestBudgetEvidence(t *testing.T) {
	for n, want := range map[int]string{101: "failed", 90: "insufficient_evidence"} {
		tr := trace.Trace{Steps: []trace.Step{
			{Kind: "model", End: &trace.Position{Sequence: 3}, Response: &as.ModelResponse{Usage: &as.Usage{TotalTokens: n}}},
			{Kind: "model", Frames: []trace.Frame{{Chunk: as.Chunk{Usage: &as.Usage{TotalTokens: 20}}}}},
		}}
		if v := CheckBudget(tr, Budget{MaxTokens: new(int64(100))}); v.Status != want || v.Usage.Confirmed != int64(n) {
			t.Fatal(v)
		}
	}
}
