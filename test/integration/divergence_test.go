// Test coverage:
// - Persisted replay divergences, cursor positions, and Tripwire bypasses.
// - Pending, failed, and damaged recordings rejected before replay.
package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/demoagent"
	mysqlstorage "github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
)

func testReplayDivergence(t *testing.T, ctx context.Context, store *mysqlstorage.Recorder, run recording.Run, config demoagent.AgentConfig, want agentscope.Message, baseURL string, counts *callCounts) {
	t.Helper()
	guardedModel := newProvider(t, fixtureAPIKey, baseURL, &http.Client{
		Transport: &replay.TripwireRoundTripper{Target: "deepseek"},
	})
	scenarios := []struct {
		name         string
		kind         replay.ReplayErrorKind
		field        string
		sequence     uint64
		nextSequence uint64
		editRequest  func(*agentscope.ModelRequest)
	}{
		{name: "input", kind: replay.ErrKindInputMismatch, field: "input", nextSequence: 1},
		{name: "config", kind: replay.ErrKindConfigMismatch, nextSequence: 1},
		{name: "model name", kind: replay.ErrKindRequestMismatch, field: "model", sequence: 2, nextSequence: 2, editRequest: func(r *agentscope.ModelRequest) { r.Model = "changed" }},
		{name: "message", kind: replay.ErrKindRequestMismatch, field: "messages[1].content", sequence: 2, nextSequence: 2, editRequest: func(r *agentscope.ModelRequest) { r.Messages[1].Content = fixtureAPIKey }},
		{name: "parameter", kind: replay.ErrKindRequestMismatch, field: "parameters.temperature", sequence: 2, nextSequence: 2, editRequest: func(r *agentscope.ModelRequest) { r.Parameters.Temperature = new(0.0) }},
		{name: "tool definition", kind: replay.ErrKindRequestMismatch, field: "tools[0].parameters", sequence: 2, nextSequence: 2, editRequest: func(r *agentscope.ModelRequest) { r.Tools[0].Parameters = json.RawMessage(`{"type":"string"}`) }},
		{name: "tool name", kind: replay.ErrKindRequestMismatch, field: "tool_name", sequence: 4, nextSequence: 4},
		{name: "tool arguments", kind: replay.ErrKindRequestMismatch, field: "arguments", sequence: 4, nextSequence: 4},
		{name: "extra call", kind: replay.ErrKindUnexpectedCall, sequence: 12, nextSequence: 12},
		{name: "early return", kind: replay.ErrKindUnconsumedEvents, sequence: 2, nextSequence: 2},
		{name: "model bypass", kind: replay.ErrKindTripwire, nextSequence: 2},
		{name: "tool bypass", kind: replay.ErrKindTripwire, nextSequence: 4},
	}
	for _, tt := range scenarios {
		t.Run(tt.name, func(t *testing.T) {
			counts.assertNoCalls(t)
			session := openSession(t, ctx, store, run.ID)
			historyModel := replayModel(t, session)
			var model agentscope.Model = historyModel
			if tt.editRequest != nil {
				model = modelFunc(func(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
					tt.editRequest(&request)
					return historyModel.Generate(ctx, request)
				})
			}
			if tt.name == "model bypass" {
				model = guardedModel
			}
			tools := registerProductTools(t, func(tool agentscope.RegisteredTool) agentscope.RegisteredTool {
				name := tool.Definition.Name
				tool.Executor = replayTool(t, session, name)
				if name == "get_product_info" {
					switch tt.name {
					case "tool name":
						tool.Executor = replayTool(t, session, "get_inventory")
					case "tool arguments":
						executor := tool.Executor
						tool.Executor = toolFunc(func(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
							return executor.Execute(ctx, json.RawMessage(`{"product_id":"P1002","token":"`+fixtureAPIKey+`"}`))
						})
					case "tool bypass":
						tool.Executor = &replay.TripwireToolExecutor{Name: name}
					}
				}
				return tool
			})
			input, current := run.Input, config
			switch tt.name {
			case "input":
				input = fixtureAPIKey
			case "config":
				current.MaxModelCall++
			}
			agent := demoagent.NewAgent(model, tools, current)
			_, err := replay.ReplayRun(ctx, session, input, configComparer(current), func(ctx context.Context) (agentscope.Message, error) {
				if tt.name == "early return" {
					return want, nil
				}
				output, err := agent.Run(ctx, input)
				if err == nil && tt.name == "extra call" {
					_, err = model.Generate(ctx, agentscope.ModelRequest{})
				}
				return output, err
			})
			failure := assertReplayError(t, err, tt.kind, run.ID, tt.sequence)
			if tt.field != "" && (failure.Mismatch == nil || failure.Mismatch.Field != tt.field) {
				t.Fatalf("expected mismatch field %q, got %#v", tt.field, failure.Mismatch)
			}
			assertNoSecret(t, fixtureAPIKey, failure.Mismatch)
			next, err := session.NextEvent()
			if err != nil || next.Sequence != tt.nextSequence || next.RunID != run.ID {
				t.Fatalf("first unconsumed event: sequence=%d, kind=%s, error=%v", next.Sequence, next.Kind, err)
			}
		})
	}
}

func assertReplayError(t *testing.T, err error, kind replay.ReplayErrorKind, runID string, sequence uint64) *replay.ReplayError {
	t.Helper()
	var failure *replay.ReplayError
	if !errors.As(err, &failure) {
		t.Fatalf("expected ReplayError of kind %s, got %v", kind, err)
	}
	assertNoSecret(t, fixtureAPIKey, err.Error())
	if failure.Kind != kind || failure.Sequence != sequence || kind != replay.ErrKindTripwire && failure.RunID != runID {
		t.Fatalf("unexpected replay diagnostic: kind=%s run=%q sequence=%d", failure.Kind, failure.RunID, failure.Sequence)
	}
	return failure
}

func testUnusableRecordings(t *testing.T, ctx context.Context, db *sql.DB, store *mysqlstorage.Recorder, successfulRun recording.Run, config demoagent.AgentConfig) {
	t.Helper()
	for _, status := range []recording.RecordingStatus{recording.RecordingPending, recording.RecordingFailed} {
		t.Run("reject "+string(status)+" recording", func(t *testing.T) {
			run := newRun(t, db, config)
			if err := store.StartRun(ctx, run); err != nil {
				t.Fatal(err)
			}
			if status == recording.RecordingFailed {
				if err := store.Append(ctx, recording.ExecutionEvent{
					RunID: run.ID, Kind: recording.EventToolCallStarted, CallID: "unfinished-tool",
					ToolName: "get_product_info", ToolInput: json.RawMessage(`{"product_id":"P1001"}`),
				}); err != nil {
					t.Fatal(err)
				}
				runErr := &recording.WriteError{Stage: "tool_call_finished", Cause: errors.New("injected write failure")}
				var incomplete *recording.WriteError
				if err := store.FinishRun(ctx, run.ID, nil, runErr); !errors.As(err, &incomplete) {
					t.Fatalf("expected incomplete recording, got %v", err)
				}
			}
			savedSnapshot, err := store.Snapshot(ctx, run.ID)
			saved := savedSnapshot.Run
			if err != nil || saved.RecordingStatus != status {
				t.Fatalf("expected recording status %s, got %s: %v", status, saved.RecordingStatus, err)
			}
			_, err = replay.OpenSession(ctx, store, run.ID)
			assertReplayError(t, err, replay.ErrKindInvalidRecording, run.ID, 0)
		})
	}
	t.Run("reject missing event in MySQL", func(t *testing.T) {
		// Corrupt only this test's recording after all successful replays.
		result, err := db.ExecContext(ctx, "DELETE FROM execution_events WHERE run_id = ? AND `sequence` = ?", successfulRun.ID, 4)
		if err != nil {
			t.Fatal(err)
		}
		if rows, err := result.RowsAffected(); err != nil || rows != 1 {
			t.Fatalf("expected to remove one event, removed %d: %v", rows, err)
		}
		_, err = replay.OpenSession(ctx, store, successfulRun.ID)
		assertReplayError(t, err, replay.ErrKindInvalidRecording, successfulRun.ID, 0)
	})
}
