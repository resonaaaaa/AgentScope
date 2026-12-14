// Test coverage:
// - Model and tool matching, field order, and mismatch metadata.
// - JSON equivalence, number precision, and safe diagnostics.
package replay_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/replay"
)

// modelRequestFixture returns a representative ModelRequest for testing.
func modelRequestFixture() agentscope.ModelRequest {
	return agentscope.ModelRequest{
		Model: "stub",
		Parameters: agentscope.ModelParameters{
			Temperature: new(0.0), TopP: new(0.0), MaxTokens: new(0), ToolChoice: agentscope.ToolChoiceAuto,
		},
		Tools: []agentscope.ToolDefinition{
			{Name: "lookup", Description: "find item", Parameters: json.RawMessage(`{"type":"object","required":["id"]}`)},
			{Name: "status"},
		},
		Messages: []agentscope.Message{
			{Role: agentscope.RoleUser, Content: "hello"},
			{Role: agentscope.RoleAssistant, ToolCalls: []agentscope.ToolCall{
				{ID: "call-1", Name: "lookup", Arguments: json.RawMessage(`{"id":9007199254740993,"flags":[true,null]}`)},
			}},
			{Role: agentscope.RoleTool, Content: `{"found":true}`, ToolCallID: "call-1"},
		},
	}
}

func assertMismatch(t *testing.T, got *replay.Mismatch, callKind, field string) {
	t.Helper()
	if got == nil || got.RunID != "run-match" || got.Sequence != 7 || got.CallKind != callKind || got.Field != field {
		t.Fatalf("mismatch = %#v, want %s %s at run-match sequence 7", got, callKind, field)
	}
}

func TestMatchModelRequestEquivalentJSON(t *testing.T) {
	want, got := modelRequestFixture(), modelRequestFixture()
	got.Tools[0].Parameters = json.RawMessage(` { "required": [ "id" ], "type": "object" } `)
	got.Messages[1].ToolCalls[0].Arguments = json.RawMessage(`{ "flags": [ true, null ], "id": 9007199254740993 }`)
	if diff := replay.MatchModelRequest("run-match", 7, want, got); diff != nil {
		t.Fatalf("equivalent request mismatch: %#v", diff)
	}
}

func TestMatchModelRequestReportsFieldPath(t *testing.T) {
	for _, tt := range []struct {
		field string
		edit  func(*agentscope.ModelRequest)
	}{
		{"model", func(r *agentscope.ModelRequest) { r.Model = "different" }},
		{"parameters.temperature", func(r *agentscope.ModelRequest) { r.Parameters.Temperature = nil }},
		{"parameters.temperature", func(r *agentscope.ModelRequest) { r.Parameters.Temperature = new(0.5) }},
		{"parameters.top_p", func(r *agentscope.ModelRequest) { r.Parameters.TopP = nil }},
		{"parameters.max_tokens", func(r *agentscope.ModelRequest) { r.Parameters.MaxTokens = nil }},
		{"parameters.max_tokens", func(r *agentscope.ModelRequest) { r.Parameters.MaxTokens = new(16) }},
		{"parameters.tool_choice", func(r *agentscope.ModelRequest) { r.Parameters.ToolChoice = agentscope.ToolChoiceRequired }},
		{"tools.length", func(r *agentscope.ModelRequest) { r.Tools = r.Tools[:1] }},
		{"tools[0].name", func(r *agentscope.ModelRequest) { r.Tools[0], r.Tools[1] = r.Tools[1], r.Tools[0] }},
		{"tools[0].description", func(r *agentscope.ModelRequest) { r.Tools[0].Description = "changed" }},
		{"tools[0].parameters", func(r *agentscope.ModelRequest) { r.Tools[0].Parameters = json.RawMessage(`{"type":"array"}`) }},
		{"tools[1].parameters", func(r *agentscope.ModelRequest) { r.Tools[1].Parameters = json.RawMessage(`null`) }},
		{"tools[1].parameters", func(r *agentscope.ModelRequest) { r.Tools[1].Parameters = json.RawMessage(`{}`) }},
		{"messages.length", func(r *agentscope.ModelRequest) { r.Messages = r.Messages[:2] }},
		{"messages[0].role", func(r *agentscope.ModelRequest) { r.Messages[0], r.Messages[1] = r.Messages[1], r.Messages[0] }},
		{"messages[0].content", func(r *agentscope.ModelRequest) { r.Messages[0].Content = "hello " }},
		{"messages[2].tool_call_id", func(r *agentscope.ModelRequest) { r.Messages[2].ToolCallID = "call-2" }},
		{"messages[1].tool_calls.length", func(r *agentscope.ModelRequest) { r.Messages[1].ToolCalls = nil }},
		{"messages[1].tool_calls[0].id", func(r *agentscope.ModelRequest) { r.Messages[1].ToolCalls[0].ID = "call-2" }},
		{"messages[1].tool_calls[0].name", func(r *agentscope.ModelRequest) { r.Messages[1].ToolCalls[0].Name = "status" }},
		{"messages[1].tool_calls[0].arguments", func(r *agentscope.ModelRequest) { r.Messages[1].ToolCalls[0].Arguments = json.RawMessage(`{"id":`) }},
	} {
		t.Run(tt.field, func(t *testing.T) {
			want, got := modelRequestFixture(), modelRequestFixture()
			tt.edit(&got)
			assertMismatch(t, replay.MatchModelRequest("run-match", 7, want, got), "model", tt.field)
		})
	}
}

// this test ensures that the matcher reports the first difference in a model request, even if there are multiple differences.
func TestMatchModelRequestUsesFirstDifference(t *testing.T) {
	want, got := modelRequestFixture(), modelRequestFixture()
	got.Model = "another-model"
	got.Parameters.Temperature = nil
	got.Parameters.ToolChoice = agentscope.ToolChoiceNone
	got.Tools[0].Description = "another description"
	got.Messages[0].Content = "another message"
	for _, step := range []struct {
		field string
		fix   func()
	}{
		{"model", func() { got.Model = want.Model }},
		{"parameters.temperature", func() { got.Parameters.Temperature = new(0.0) }},
		{"parameters.tool_choice", func() { got.Parameters.ToolChoice = want.Parameters.ToolChoice }},
		{"tools[0].description", func() { got.Tools[0].Description = want.Tools[0].Description }},
		{"messages[0].content", func() { got.Messages[0].Content = want.Messages[0].Content }},
	} {
		assertMismatch(t, replay.MatchModelRequest("run-match", 7, want, got), "model", step.field)
		step.fix()
	}
	if diff := replay.MatchModelRequest("run-match", 7, want, got); diff != nil {
		t.Fatalf("fixed request mismatch: %#v", diff)
	}
}

func TestMatchToolCallComparesNameBeforeArguments(t *testing.T) {
	want, got := json.RawMessage(`{"id":1}`), json.RawMessage(`{"id":2}`)
	assertMismatch(t, replay.MatchToolCall("run-match", 7, "lookup", want, "status", got), "tool", "tool_name")
	assertMismatch(t, replay.MatchToolCall("run-match", 7, "lookup", want, "lookup", got), "tool", "arguments")
}

// this test ensures that the matcher does not consider two JSON objects equivalent if they differ in number precision or type.
func TestMatchToolCallJSONSemantics(t *testing.T) {
	for _, tt := range []struct {
		name     string
		expected string
		actual   string
		equal    bool
	}{
		{"nested object order and whitespace", `{"z":{"b":true,"a":null},"a":[1,2]}`, ` {"a": [1, 2], "z": {"a":null,"b":true} } `, true},
		{"escaped string", `{"name":"\u0061"}`, `{"name":"a"}`, true},
		{"array order", `{"ids":[1,2]}`, `{"ids":[2,1]}`, false},
		{"integer and decimal literals", `{"id":1}`, `{"id":1.0}`, false},
		{"distinct large integers", `{"id":9007199254740992}`, `{"id":9007199254740993}`, false},
		{"number and string", `{"id":1}`, `{"id":"1"}`, false},
		{"null versus absent field", `{"id":null}`, `{}`, false},
		{"trailing JSON value", `{}`, `{} {}`, false},
		{"duplicate key", `{"id":2}`, `{"id":1,"id":2}`, false},
		{"escaped duplicate in array", `[{"id":1,"\u0069d":2}]`, `[{"id":2}]`, false},
		{"malformed expected JSON", `{"id":`, `{}`, false},
		{"identical malformed JSON", `{"id":`, `{"id":`, false},
		{"missing arguments", "", "", false},
		{"scalar number equal", `42`, `42`, true},
		{"scalar string equal", `"ok"`, `"ok"`, true},
		{"scalar bool vs null", `true`, `null`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			diff := replay.MatchToolCall("run-match", 7, "lookup", json.RawMessage(tt.expected), "lookup", json.RawMessage(tt.actual))
			if tt.equal {
				if diff != nil {
					t.Fatalf("equivalent arguments mismatch: %#v", diff)
				}
				return
			}
			assertMismatch(t, diff, "tool", "arguments")
		})
	}
}

// this test ensures that the mismatch diagnostics do not expose sensitive payloads, and that they are bounded in length.
func TestMatcherDiagnosticsDoNotExposePayloads(t *testing.T) {
	const secretKey = "sensitive-json-key"
	const secretValue = "sk-example-sensitive-value"
	const privateText = "private notes with token "
	want, got := modelRequestFixture(), modelRequestFixture()
	want.Messages[0].Content = privateText + secretValue + strings.Repeat("x", 4096)
	got.Messages[0].Content = "changed"
	modelDiff := replay.MatchModelRequest("run-match", 7, want, got)
	assertMismatch(t, modelDiff, "model", "messages[0].content")
	toolDiff := replay.MatchToolCall("run-match", 7, "lookup",
		json.RawMessage(`{"`+secretKey+`":"`+secretValue+`"}`), "lookup",
		json.RawMessage(`{"`+secretKey+`":"`+secretValue+`",`))
	assertMismatch(t, toolDiff, "tool", "arguments")
	if toolDiff.Actual != "invalid JSON" {
		t.Fatalf("invalid payload summary = %q", toolDiff.Actual)
	}
	for _, diff := range []*replay.Mismatch{modelDiff, toolDiff} {
		failure := &replay.ReplayError{
			Kind: replay.ErrKindRequestMismatch, RunID: diff.RunID, Sequence: diff.Sequence, Mismatch: diff,
		}
		diagnostic := failure.Error()
		if !strings.Contains(diagnostic, diff.Field) || len(diagnostic) > 256 {
			t.Errorf("expected bounded diagnostic with field %q; got %d bytes", diff.Field, len(diagnostic))
		}
		for _, text := range []string{diff.Expected, diff.Actual, diagnostic} {
			if strings.Contains(text, secretKey) || strings.Contains(text, secretValue) || strings.Contains(text, privateText) {
				t.Errorf("diagnostic for %s exposed raw payload", diff.Field)
			}
		}
	}
}
