package recording

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/analysis/inspect"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
	"github.com/resonaaaaa/AgentScope/storage/memory"
	"github.com/resonaaaaa/AgentScope/trace"
)

type fakeModel struct{}

func (fakeModel) Call(_ context.Context, _ as.ModelRequest) (as.ModelResponse, error) {
	return as.ModelResponse{
		Message: as.Message{
			Role: as.RoleAssistant,
			ToolCalls: []as.ToolCall{
				{ID: "tc_1", Name: "lookup", Arguments: json.RawMessage(`{"k":"a"}`)},
				{ID: "tc_2", Name: "lookup", Arguments: json.RawMessage(`{"k":"b"}`)},
			},
		},
		FinishReason: as.FinishReason("tool_calls"),
		Usage:        &as.Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
	}, nil
}

type fakeTool struct{}

func (fakeTool) Execute(_ context.Context, req as.ToolCallRequest) (as.ToolResult, error) {
	if string(req.Arguments) == `{"k":"b"}` {
		return as.ToolResult{Error: &as.ToolError{Code: "not_found", Message: "missing item"}}, nil
	}
	return as.ToolResult{Output: json.RawMessage(`{"ok":true}`)}, nil
}

func TestBuildProjectedRunMatchesInspectAndVerifiesMetadata(t *testing.T) {
	store := memory.New()
	scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: store})
	if err != nil {
		t.Fatal(err)
	}
	defer scope.Close()

	taskID := d.NewID()
	attemptID := d.NewID()
	workerID := "worker-1"
	meta := map[string]json.RawMessage{
		"task_id":    json.RawMessage(`"` + taskID + `"`),
		"attempt_id": json.RawMessage(`"` + attemptID + `"`),
		"worker_id":  json.RawMessage(`"` + workerID + `"`),
	}
	run, err := scope.StartRun(t.Context(), as.RunOptions{
		AgentType:    "demo",
		AgentVersion: "1",
		Input:        as.JSONEvidence(json.RawMessage(`{"q":"hi"}`)),
		Config:       json.RawMessage(`{}`),
		Metadata:     meta,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, ref, err := run.ModelCall(t.Context(), as.ModelRequest{Model: "m1", Messages: []as.Message{{Role: as.RoleUser, Content: "hi"}}}, fakeModel{}, as.ModelCallOptions{InvocationKey: "round-1"})
	if err != nil {
		t.Fatal(err)
	}
	// Execute tool declarations out of order (second first, then first).
	if _, err := run.ExecuteTool(t.Context(), ref, resp.Message.ToolCalls[1], fakeTool{}); err != nil {
		t.Fatal(err)
	}
	if _, err := run.ExecuteTool(t.Context(), ref, resp.Message.ToolCalls[0], fakeTool{}); err != nil {
		t.Fatal(err)
	}
	if err := run.Finish(t.Context(), as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.JSONEvidence(json.RawMessage(`{"done":true}`))}); err != nil {
		t.Fatal(err)
	}

	events, err := store.Snapshot(t.Context(), run.ID())
	if err != nil {
		t.Fatal(err)
	}

	binding := ports.AttemptBinding{
		OwnerID:   "team-a",
		TaskID:    taskID,
		AttemptID: attemptID,
		WorkerID:  workerID,
		RunID:     run.ID(),
		Status:    "succeeded",
		Terminal:  true,
	}

	// Wrong attempt metadata must be rejected with ErrRecordingCorrupt.
	wrongBinding := binding
	wrongBinding.AttemptID = d.NewID()
	if _, err := BuildProjectedRun(wrongBinding, events, nil, time.Now().UTC()); !errors.Is(err, d.ErrRecordingCorrupt) {
		t.Fatalf("expected ErrRecordingCorrupt for wrong attempt binding, got %v", err)
	}

	// Valid binding produces projection matching Go trace + inspect.
	proj, err := BuildProjectedRun(binding, events, nil, time.Now().UTC())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	tr, err := trace.FromEvents(run.ID(), events)
	if err != nil {
		t.Fatal(err)
	}
	tl := inspect.Describe(tr)

	if proj.summary.RecordingState != d.RecordingStateComplete {
		t.Fatalf("expected complete, got %s", proj.summary.RecordingState)
	}
	if proj.summary.Inspect.ModelCalls != tl.ModelCalls ||
		proj.summary.Inspect.ToolCalls != tl.ToolCalls ||
		proj.summary.Inspect.BusinessFailures != tl.BusinessFailures {
		t.Fatalf("inspect mismatch: got %+v want %+v", proj.summary.Inspect, tl)
	}
	if proj.summary.Usage.ConfirmedTokens != 15 || proj.summary.Usage.Status != "complete" {
		t.Fatalf("usage mismatch: %+v", proj.summary.Usage)
	}
	if len(proj.calls) != 3 {
		t.Fatalf("expected 3 calls, got %d", len(proj.calls))
	}
	// First executed tool was declaration index 1 (business error), second was declaration index 0.
	if proj.calls[1].DeclarationIndex == nil || *proj.calls[1].DeclarationIndex != 1 || proj.calls[1].Status != "business_error" {
		t.Fatalf("unexpected first tool call: %+v", proj.calls[1])
	}
	if proj.calls[2].DeclarationIndex == nil || *proj.calls[2].DeclarationIndex != 0 || proj.calls[2].Status != "succeeded" {
		t.Fatalf("unexpected second tool call: %+v", proj.calls[2])
	}
	if proj.calls[1].SourceStartSequence != proj.calls[0].StartSequence {
		t.Fatalf("tool call source mismatch: tool=%s model=%s", proj.calls[1].SourceStartSequence, proj.calls[0].StartSequence)
	}

	// Verify incomplete prefix distinguishes in_progress vs incomplete.
	partialEvents := events[:len(events)-1]
	inProgBinding := binding
	inProgBinding.Terminal = false
	inProg, err := BuildProjectedRun(inProgBinding, partialEvents, nil, time.Now().UTC())
	if err != nil || inProg.summary.RecordingState != d.RecordingStateInProgress {
		t.Fatalf("expected in_progress for running attempt without RunFinished, got %+v err=%v", inProg, err)
	}
	incomp, err := BuildProjectedRun(binding, partialEvents, nil, time.Now().UTC())
	if err != nil || incomp.summary.RecordingState != d.RecordingStateIncomplete || !incomp.summary.Run.MissingRunEnd {
		t.Fatalf("expected incomplete for terminal attempt without RunFinished, got %+v err=%v", incomp, err)
	}
}
