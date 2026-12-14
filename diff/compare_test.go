// Tests deterministic alignment, semantic and metric differences, observation gaps, and safe reports.
package diff

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func model(prompt ...string) inspect.Step {
	var messages []agentscope.Message
	for i, content := range prompt {
		role := agentscope.RoleUser
		if i == 0 {
			role = agentscope.RoleSystem
		}
		messages = append(messages, agentscope.Message{Role: role, Content: content})
	}
	return inspect.Step{Kind: inspect.ModelStep,
		ModelInput:  &agentscope.ModelRequest{Model: "stub", Messages: messages},
		ModelOutput: &agentscope.ModelResponse{Message: agentscope.Message{Role: agentscope.RoleAssistant, Content: "ok"}, FinishReason: agentscope.FinishReasonStop},
	}
}

func tool(name, input string) inspect.Step {
	return inspect.Step{Kind: inspect.ToolStep, ToolName: name, ToolInput: json.RawMessage(input), ToolOutput: json.RawMessage("true")}
}

func trace(id string, steps ...inspect.Step) inspect.Trace {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	r := recording.Run{ID: id, AgentType: "demo", AgentVersion: "v1", StartedAt: start, FinishedAt: &end,
		Status: recording.RunSucceeded, RecordingStatus: recording.RecordingComplete,
		Output: &agentscope.Message{Role: agentscope.RoleAssistant, Content: "done"},
	}
	next := uint64(2)
	for i := range steps {
		s := &steps[i]
		s.StartedSequence, s.StartedAt, s.CallID = next, start, fmt.Sprintf("%s-%d", id, i)
		next++
		if s.ModelOutput != nil || s.ToolOutput != nil || s.Error != nil {
			finish := next
			s.FinishedSequence, s.FinishedAt = &finish, &end
			next++
		}
	}
	r.LastSequence = next
	return inspect.Trace{Run: r, Steps: steps}
}

func compare(t *testing.T, a, b inspect.Trace) DiffReport {
	t.Helper()
	r, err := Compare(Input{Trace: a}, Input{Trace: b}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func paths(changes []FieldChange) []string {
	var out []string
	for _, change := range changes {
		out = append(out, change.Path)
	}
	return out
}

func TestConditionsAndMetricsDoNotCauseDivergence(t *testing.T) {
	a := trace("left", model("prompt A"), model("prompt A", "same"), model("prompt A", "same", "later"))
	b := trace("right", model("prompt B"), model("prompt B", "same"), model("prompt B", "same", "later"))
	a.Run.Config, b.Run.Config = nil, json.RawMessage("null")
	b.Steps[0].ModelInput.Tools = []agentscope.ToolDefinition{{Name: "lookup", Parameters: json.RawMessage("{}")}}
	b.Steps[1].ModelInput.Tools, b.Steps[2].ModelInput.Tools = b.Steps[0].ModelInput.Tools, b.Steps[0].ModelInput.Tools
	b.Steps[1].ModelOutput.Usage = &agentscope.Usage{TotalTokens: 4}
	end := b.Run.FinishedAt.Add(time.Second)
	b.Run.FinishedAt, b.Steps[1].FinishedAt = &end, &end
	r := compare(t, a, b)
	p := paths(r.ConditionChanges)
	for _, want := range []string{"run.config", "model_input.messages[0].content", "model_input.tools.length"} {
		if !slices.Contains(p, want) {
			t.Errorf("missing %s in %v", want, p)
		}
	}
	if r.FirstDivergence() != nil || len(r.StepDiffs) != 3 || len(r.Metrics.Steps) != 1 ||
		r.Metrics.Baseline.Tokens.Status != inspect.TokenUsageUnavailable || r.Metrics.Candidate.Tokens.Status != inspect.TokenUsagePartial ||
		r.Metrics.Steps[0].BaselineObservations.Usage != nil {
		t.Fatalf("unexpected report: %+v", r)
	}
	self := compare(t, a, a)
	if self.ChangeCount() != 0 || self.FirstDivergence() != nil || len(self.Metrics.Steps) != 0 {
		t.Fatalf("self diff = %+v", self)
	}
}

func TestExecutionChangesUseSemanticJSONAndIgnoreIdentifiers(t *testing.T) {
	a := trace("old", model("same"), tool("lookup", `{"n":9007199254740993,"array":[1,2]}`), tool("one", `{"n":9007199254740993}`))
	b := trace("new", model("same"), tool("lookup", `{"array":[1.000,2e0],"n":9007199254740993e0}`), tool("two", `{"n":9007199254740992}`))
	for i, tr := range []inspect.Trace{a, b} {
		out := tr.Steps[0].ModelOutput
		out.FinishReason = agentscope.FinishReasonToolCall
		out.Message.ToolCalls = []agentscope.ToolCall{{ID: fmt.Sprint(i), Name: "lookup", Arguments: json.RawMessage(`{"x":-0}`)}}
		tr.Steps[0].ModelInput.Messages[0].ToolCallID = fmt.Sprint(i)
	}
	b.Steps[0].ModelOutput.Message.ToolCalls[0].Arguments = json.RawMessage(`{"x":0e9999999999999999999999}`)
	b.Run.Output.Content = "changed"
	r := compare(t, a, b)
	if r.StepDiffs[0].Classification != Unchanged || r.StepDiffs[1].Classification != Unchanged ||
		!slices.Equal(paths(r.StepDiffs[2].Changes), []string{"tool_name", "tool_input"}) ||
		!slices.Equal(paths(r.RunResultChanges), []string{"run.output.content"}) || *r.FirstDivergence().StepIndex != 2 {
		t.Fatalf("unexpected report: %+v", r)
	}
	b.Steps[1].ToolInput = json.RawMessage(`{"array":[2,1],"n":9007199254740993}`)
	b.Steps[0].ModelOutput.Message.Content = "changed response"
	r = compare(t, a, b)
	if *r.FirstDivergence().StepIndex != 0 || !slices.Equal(paths(r.StepDiffs[0].Changes), []string{"model_output.message.content"}) ||
		!slices.Equal(paths(r.StepDiffs[1].Changes), []string{"tool_input"}) {
		t.Fatalf("unexpected report: %+v", r)
	}
}

func TestHistoryAppendAndRewrite(t *testing.T) {
	a := trace("a", model("prompt", "context"), model("prompt", "context", "A"),
		model("prompt", "context", "A", "shared"), model("prompt", "A", "shared"), model("prompt", "A", "shared", "end"))
	b := trace("b", model("prompt", "context"), model("prompt", "context", "B"),
		model("prompt", "context", "B", "shared"), model("prompt", "context", "B", "rewritten"), model("prompt", "context", "B", "rewritten", "end"))
	b.Steps[1].ModelInput.Model = "new model"
	for i := 2; i < len(b.Steps); i++ {
		b.Steps[i].ModelInput.Model = "new model"
	}
	r := compare(t, a, b)
	if !slices.Equal(paths(r.StepDiffs[1].Changes), []string{"model_input.model", "model_input.messages[2].content"}) ||
		r.StepDiffs[2].Classification != Unchanged ||
		!slices.Equal(paths(r.StepDiffs[3].Changes), []string{"model_input.messages[1]", "model_input.messages[2].content"}) ||
		r.StepDiffs[4].Classification != Unchanged {
		t.Fatalf("unexpected message changes: %+v", r.StepDiffs)
	}
}

func TestAlignmentOrderAndToolPreference(t *testing.T) {
	a := trace("a", tool("unmatched", "{}"), tool("match", "{}"), tool("match", "{}"), model("prompt"))
	b := trace("b", tool("match", `{"changed":true}`), model("prompt"), model("extra"))
	for range 3 {
		r := compare(t, a, b)
		// Among the length-two paths, pairing the earlier same-name tool wins.
		if len(r.StepDiffs) != 5 || r.StepDiffs[0].Classification != Removed ||
			r.StepDiffs[1].Baseline.CallID != "a-1" || r.StepDiffs[1].Candidate.CallID != "b-0" ||
			r.StepDiffs[2].Classification != Removed || r.StepDiffs[3].Classification != Unchanged || r.StepDiffs[4].Classification != Added {
			t.Fatalf("unexpected alignment: %+v", r.StepDiffs)
		}
	}
	budget := maxAlignmentCells
	weights := [4][3]matchWeight{
		{regularMatch, noMatch, noMatch},
		{preferredMatch, noMatch, noMatch},
		{preferredMatch, noMatch, noMatch},
		{noMatch, regularMatch, noMatch},
	}
	got, err := align(4, 3, &budget, func(i, j int) matchWeight {
		return weights[i][j]
	})
	if err != nil || !reflect.DeepEqual(got, []pair{{1, 0}, {3, 1}}) {
		t.Fatalf("preferred alignment = %v, %v", got, err)
	}
	r := compare(t, trace("a", model("prompt"), tool("lookup", "{}")), trace("b", tool("lookup", "{}"), model("prompt")))
	if len(r.StepDiffs) != 3 || r.StepDiffs[0].Classification != Removed || r.StepDiffs[1].Classification != Unchanged ||
		r.StepDiffs[2].Classification != Added || r.StepDiffs[1].Baseline.Kind != inspect.ToolStep {
		t.Fatalf("swapped kinds were not separated: %+v", r.StepDiffs)
	}
}

func TestIncompleteTailAndKnownFailure(t *testing.T) {
	a := trace("full", model("prompt"), tool("extra", "{}"), model("prompt", "next"), tool("last", "{}"))
	pending := model("prompt", "next")
	pending.ModelOutput = nil
	b := trace("partial", model("prompt"), pending)
	b.Run.FinishedAt, b.Run.Output = nil, nil
	b.Run.LastSequence--
	b.Run.Status, b.Run.RecordingStatus = recording.RunRunning, recording.RecordingFailed
	b.Run.RecordingError = &recording.RecordedError{Kind: agentscope.ErrorKindRecording, Code: "store", Message: "private error"}
	r := compare(t, a, b)
	if len(r.StepDiffs) != 3 || r.StepDiffs[1].Classification != Removed ||
		!slices.Equal(paths(r.StepDiffs[2].Changes), []string{"status"}) || len(r.RunResultChanges) != 0 {
		t.Fatalf("unexpected evidence: %+v", r)
	}
	if !slices.ContainsFunc(r.RecordingIntegrityChanges, func(c IntegrityChange) bool {
		return c.Kind == "not_observed" && c.Side == "candidate" && c.Step.ToolName == "last"
	}) {
		t.Fatal("candidate tail gap was omitted")
	}
	b = trace("partial", model("prompt"))
	b.Run.FinishedAt, b.Run.Output = nil, nil
	b.Run.LastSequence--
	b.Run.Status, b.Run.RecordingStatus = recording.RunRunning, recording.RecordingPending
	r = compare(t, a, b)
	if r.FirstDivergence() != nil || len(r.StepDiffs) != 1 || r.StepDiffs[0].Classification != Unchanged {
		t.Fatalf("an observation gap was treated as a divergence: %+v", r)
	}
	fail := trace("failed")
	fail.Run.Status, fail.Run.Output = recording.RunFailed, nil
	fail.Run.Error = &recording.RecordedError{Kind: agentscope.ErrorKindUnknown, Code: "failed", Message: "private execution error"}
	r = compare(t, trace("success"), fail)
	if !r.FirstDivergence().RunResult || len(r.RecordingIntegrityChanges) != 0 {
		t.Fatalf("run failure was misclassified: %+v", r)
	}
}

func TestRejectInvalidAndBoundedInputs(t *testing.T) {
	a := trace("a", model("prompt"), tool("lookup", "{}"))
	b := trace("b", model("prompt"), tool("lookup", "{}"))
	running := trace("running")
	running.Run.FinishedAt = nil
	running.Run.Status = recording.RunRunning
	running.Run.RecordingStatus = recording.RecordingPending
	running.Run.LastSequence = 1
	if _, err := Compare(Input{Trace: a}, Input{Trace: running}, Options{}); !errors.Is(err, ErrInvalidTrace) {
		t.Fatalf("premature result error = %v", err)
	}
	if _, err := Compare(Input{Trace: a, Format: snapshotfile.DiagnosticExport}, Input{Trace: b}, Options{}); !errors.Is(err, ErrDiagnosticExport) {
		t.Fatalf("diagnostic error = %v", err)
	}
	b.Steps[1].CallID = b.Steps[0].CallID
	if _, err := Compare(Input{Trace: a}, Input{Trace: b}, Options{}); !errors.Is(err, ErrInvalidTrace) {
		t.Fatalf("duplicate step error = %v", err)
	}
	a.Steps[0].ModelInput.Tools = []agentscope.ToolDefinition{{Parameters: json.RawMessage("{")}}
	if _, err := Compare(Input{Trace: a}, Input{Trace: a}, Options{}); !errors.Is(err, ErrInvalidTrace) {
		t.Fatalf("invalid schema error = %v", err)
	}
	steps := make([]inspect.Step, 1000)
	for i := range steps {
		steps[i] = tool("lookup", "{}")
	}
	large := trace("large", steps...)
	if _, err := Compare(Input{Trace: large}, Input{Trace: large}, Options{}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("large matrix error = %v", err)
	}
}

func TestReportDoesNotExposePayloadsOrCredentials(t *testing.T) {
	a := trace("sk-fake-api-key", model("private-prompt"), tool("given-credential", `{"value":"user:fake-password@tcp(localhost:3306)/db"}`))
	b := trace("b", model("other prompt"), tool("lookup", "{}"))
	a.Run.Input, a.Run.Config = "private-input", json.RawMessage(`{"api_key":"another-private-secret"}`)
	r, err := Compare(Input{Trace: a}, Input{Trace: b}, Options{Credentials: []string{"given-credential"}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fake-api-key", "given-credential", "fake-password", "private-input", "private-prompt", "another-private-secret"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("report retained a sensitive value")
		}
	}
}
