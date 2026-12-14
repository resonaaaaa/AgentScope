// Tests interleaved steps, partial token usage, snapshot isolation, and protected reporting.
package inspect

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestBuildDetachesSnapshotPayloads(t *testing.T) {
	newSnapshot := func() recording.Snapshot {
		at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		end := at.Add(time.Second)
		message := agentscope.Message{Role: agentscope.RoleAssistant, Content: "answer", ToolCalls: []agentscope.ToolCall{
			{ID: "call", Name: "lookup", Arguments: json.RawMessage(`{ "id": 1 }`)},
		}}
		temperature, topP, maxTokens := 0.5, 0.9, 20
		request := &agentscope.ModelRequest{
			Model: "demo", Messages: []agentscope.Message{message},
			Tools:      []agentscope.ToolDefinition{{Name: "lookup", Parameters: json.RawMessage(`{ "type": "object" }`)}},
			Parameters: agentscope.ModelParameters{Temperature: &temperature, TopP: &topP, MaxTokens: &maxTokens},
		}
		modelOutput := &agentscope.ModelResponse{Message: message, FinishReason: agentscope.FinishReasonToolCall, Usage: &agentscope.Usage{TotalTokens: 5}}
		run := recording.Run{
			ID: "trace-run", AgentType: "demo", AgentVersion: "v1", Status: recording.RunSucceeded, RecordingStatus: recording.RecordingFailed,
			Config: json.RawMessage(`{ "model": "demo" }`), StartedAt: at, FinishedAt: &end, Output: &message,
			RecordingError: &recording.RecordedError{Kind: agentscope.ErrorKindRecording, Message: "recording failed"},
		}
		events := []recording.ExecutionEvent{
			{Kind: recording.EventRunStarted},
			{Kind: recording.EventModelCallStarted, CallID: "model", ModelInput: request},
			{Kind: recording.EventModelCallFinished, CallID: "model", ModelOutput: modelOutput},
			{Kind: recording.EventToolCallStarted, CallID: "tool", ToolName: "lookup", ToolInput: json.RawMessage(`{ "id": 1 }`)},
			{Kind: recording.EventToolCallFinished, CallID: "tool", ToolName: "lookup", ToolOutput: json.RawMessage(`{ "found": true }`)},
			{Kind: recording.EventModelCallStarted, CallID: "failed-model", ModelInput: request},
			{Kind: recording.EventModelCallFinished, CallID: "failed-model", Error: &recording.RecordedError{Kind: agentscope.ErrorKindUnknown, Message: "call failed"}},
			{Kind: recording.EventRunFinished, At: end, Output: &message},
		}
		for i := range events {
			events[i].RunID = run.ID
			events[i].Sequence = uint64(i + 1)
			if events[i].At.IsZero() {
				events[i].At = at
			}
		}
		run.LastSequence = uint64(len(events))
		return recording.Snapshot{Run: run, Events: events}
	}

	snapshot, original := newSnapshot(), newSnapshot()
	trace, err := Build(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	model, tool, failed := trace.Steps[0], trace.Steps[1], trace.Steps[2]
	if !reflect.DeepEqual(trace.Run, original.Run) || !reflect.DeepEqual(model.ModelInput, original.Events[1].ModelInput) ||
		!reflect.DeepEqual(model.ModelOutput, original.Events[2].ModelOutput) || !reflect.DeepEqual(tool.ToolInput, original.Events[3].ToolInput) ||
		!reflect.DeepEqual(tool.ToolOutput, original.Events[4].ToolOutput) {
		t.Fatal("Build changed the recorded payloads")
	}
	trace.Run.Config[0] = 'x'
	trace.Run.Output.Content = "changed"
	trace.Run.Output.ToolCalls[0].Arguments[0] = 'x'
	trace.Run.RecordingError.Message = "changed"
	*trace.Run.FinishedAt = time.Time{}
	model.ModelInput.Model = "changed"
	model.ModelInput.Messages[0].Content = "changed"
	model.ModelInput.Messages[0].ToolCalls[0].Arguments[0] = 'x'
	model.ModelInput.Tools[0].Name = "changed"
	model.ModelInput.Tools[0].Parameters[0] = 'x'
	*model.ModelInput.Parameters.Temperature = 1
	*model.ModelInput.Parameters.TopP = 1
	*model.ModelInput.Parameters.MaxTokens = 1
	model.ModelOutput.Message.ToolCalls[0].Arguments[0] = 'x'
	model.ModelOutput.Usage.TotalTokens = 1
	tool.ToolInput[0], tool.ToolOutput[0] = 'x', 'x'
	*tool.FinishedAt, *tool.FinishedSequence = time.Time{}, 0
	failed.Error.Message = "changed"
	if !reflect.DeepEqual(snapshot, original) {
		t.Fatal("mutating the trace changed the source snapshot")
	}
}

func TestInspectInterleavedIncompleteRun(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	run := recording.Run{ID: "trace-run", AgentType: "demo", AgentVersion: "v1", StartedAt: at, Status: recording.RunRunning, RecordingStatus: recording.RecordingFailed}
	events := []recording.ExecutionEvent{
		{Kind: recording.EventRunStarted, At: at},
		{Kind: recording.EventModelCallStarted, CallID: "model", At: at.Add(time.Second), ModelInput: &agentscope.ModelRequest{Model: "demo"}},
		{Kind: recording.EventToolCallStarted, CallID: "tool", At: at, ToolName: "lookup", ToolInput: json.RawMessage(`{"Authorization":"Bearer fixture-private"}`)},
		{Kind: recording.EventModelCallFinished, CallID: "model", At: at, ModelOutput: &agentscope.ModelResponse{Message: agentscope.Message{Role: agentscope.RoleAssistant},
			FinishReason: agentscope.FinishReasonStop, Usage: &agentscope.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}}},
		{Kind: recording.EventModelCallStarted, CallID: "pending", At: at, ModelInput: &agentscope.ModelRequest{Model: "demo"}},
		{Kind: recording.EventToolCallFinished, CallID: "tool", At: at.Add(2 * time.Second), ToolName: "lookup", Error: &recording.RecordedError{Kind: agentscope.ErrorKindTool, Message: "tool failed"}},
	}
	run.LastSequence = uint64(len(events))
	for i := range events {
		events[i].RunID = run.ID
		events[i].Sequence = uint64(i + 1)
	}
	snapshot := recording.Snapshot{Run: run, Events: events}
	snapshot.Run.RecordingError = &recording.RecordedError{Kind: agentscope.ErrorKindRecording, Message: "write failed"}
	trace, err := Build(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := trace.Validate(); err != nil {
		t.Fatal(err)
	}
	invalid := snapshot
	invalid.Run.Output = &agentscope.Message{Role: agentscope.RoleAssistant, Content: "premature"}
	if _, err := Build(invalid); err == nil {
		t.Fatal("running snapshot accepted output")
	}
	invalid.Run.Output = nil
	invalid.Run.Error = &recording.RecordedError{Kind: agentscope.ErrorKindAgent, Message: "premature"}
	if _, err := Build(invalid); err == nil {
		t.Fatal("running snapshot accepted an execution error")
	}
	report, err := NewReport(snapshotfile.LoadedSnapshot{Snapshot: snapshot}, snapshotfile.DiagnosticOptions{})
	if err != nil {
		t.Fatal(err)
	}
	steps, summary := report.Steps, report.Summary
	if len(steps) != 3 || steps[0].Status != StepSucceeded || *steps[0].FinishedSequence != 4 || steps[0].Duration != nil ||
		steps[1].Status != StepFailed || *steps[1].FinishedSequence != 6 || *steps[1].Duration != 2*time.Second ||
		steps[2].Status != StepPending || steps[2].FinishedSequence != nil || summary.Duration != nil {
		t.Fatalf("incorrect timeline: %#v", steps)
	}
	if summary.ModelCalls != 2 || summary.ToolCalls != 1 || summary.CompletedSteps != 2 || summary.FailedSteps != 1 || summary.PendingSteps != 1 ||
		summary.Tokens.ReportedCalls != 1 || summary.Tokens.MissingCalls != 1 || summary.Tokens.TotalTokens != 5 || summary.Tokens.Status != TokenUsagePartial {
		t.Fatalf("incorrect summary: %#v", summary)
	}
	text, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(text), "fixture-private") || len(report.Presentation.RedactedPaths) != 1 || !strings.Contains(string(snapshot.Events[2].ToolInput), "fixture-private") {
		t.Fatal("report disclosed a credential or mutated the recording")
	}
	traces := []struct {
		steps []Step
		want  TokenUsageStatus
	}{{[]Step{steps[0].Step}, TokenUsageComplete}, {[]Step{steps[2].Step}, TokenUsageUnavailable}, {nil, TokenUsageUnavailable}}
	for _, tt := range traces {
		if got := (Trace{Steps: tt.steps}).Summary().Tokens.Status; got != tt.want {
			t.Errorf("usage status=%s, want %s", got, tt.want)
		}
	}
}
