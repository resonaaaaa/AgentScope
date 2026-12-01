// Test coverage:
// - Recorded model and tool results, errors, and cursor preservation on mismatch.
// - Model and tool call order, including two tools called out of order.
package replay_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
)

func TestReplayAdaptersKeepCursorAtMismatch(t *testing.T) {
	run, events := sessionFixture()
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	model, err := replay.NewReplayModel(session)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := replay.NewReplayToolExecutor("lookup", session)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.ConsumeRunStarted(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := model.Generate(canceled, *events[1].ModelInput); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled model call = %v", err)
	}
	_, err = tool.Execute(ctx, events[3].ToolInput)
	failure := replayFailure(t, err, replay.ErrKindRequestMismatch, run.ID, 2)
	if diff := failure.Mismatch; diff == nil || diff.Field != "call_kind" || diff.Expected != "model" || diff.Actual != "tool" {
		t.Fatalf("wrong call kind diagnostic: %#v", failure)
	}
	badRequest := *events[1].ModelInput
	badRequest.Model = "different"
	_, err = model.Generate(ctx, badRequest)
	failure = replayFailure(t, err, replay.ErrKindRequestMismatch, run.ID, 2)
	if failure.Mismatch == nil || failure.Mismatch.Field != "model" {
		t.Fatalf("wrong model mismatch diagnostic: %#v", failure)
	}
	assertReplayCursor(t, session, events[1])
	response, err := model.Generate(ctx, *events[1].ModelInput)
	if err != nil || !reflect.DeepEqual(response, *events[2].ModelOutput) {
		t.Fatalf("recorded response = %#v, %v", response, err)
	}
	_, err = model.Generate(ctx, *events[1].ModelInput)
	failure = replayFailure(t, err, replay.ErrKindRequestMismatch, run.ID, 4)
	if diff := failure.Mismatch; diff == nil || diff.Expected != "tool" || diff.Actual != "model" {
		t.Fatalf("wrong call kind diagnostic: %#v", failure)
	}
	_, err = tool.Execute(ctx, json.RawMessage(`{"id":2}`))
	failure = replayFailure(t, err, replay.ErrKindRequestMismatch, run.ID, 4)
	if failure.Mismatch == nil || failure.Mismatch.Field != "arguments" {
		t.Fatalf("wrong tool mismatch diagnostic: %#v", failure)
	}
	assertReplayCursor(t, session, events[3])
	result, err := tool.Execute(ctx, json.RawMessage(` { "id" : 1 } `))
	if err != nil || string(result) != string(events[4].ToolOutput) {
		t.Fatalf("recorded tool result = %s, %v", result, err)
	}
	_, err = tool.Execute(ctx, events[3].ToolInput)
	replayFailure(t, err, replay.ErrKindUnexpectedCall, run.ID, 6)
	if err := session.ConsumeRunFinished(); err != nil {
		t.Fatal(err)
	}
	if err := session.VerifyExhausted(); err != nil {
		t.Fatal(err)
	}
}

func assertReplayCursor(t *testing.T, session *replay.Session, expected recording.ExecutionEvent) {
	t.Helper()
	event, err := session.NextEvent()
	if err != nil || event.Sequence != expected.Sequence || event.Kind != expected.Kind || event.CallID != expected.CallID {
		t.Fatalf("next event = %#v, %v, want %s at sequence %d", event, err, expected.Kind, expected.Sequence)
	}
}

func TestReplayAdaptersConsumeRecordedErrors(t *testing.T) {
	run, events := sessionFixture()
	events[2].ModelOutput = nil
	events[2].Error = recording.RecordError(context.DeadlineExceeded)
	events[4].ToolOutput = nil
	events[4].Error = recording.RecordError(context.Canceled)
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.ConsumeRunStarted(); err != nil {
		t.Fatal(err)
	}
	model, err := replay.NewReplayModel(session)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := replay.NewReplayToolExecutor("lookup", session)
	if err != nil {
		t.Fatal(err)
	}

	assertHistoricalError := func(err, cause error, want *recording.RecordedError) {
		t.Helper()
		var recorded *replay.RecordedCallError
		if !errors.As(err, &recorded) || !errors.Is(err, cause) || recorded.ErrorKind() != want.Kind || recorded.ErrorCode() != want.Code {
			t.Fatalf("historical error = %v, want %#v", err, want)
		}
	}
	_, err = model.Generate(t.Context(), *events[1].ModelInput)
	assertHistoricalError(err, context.DeadlineExceeded, events[2].Error)
	_, err = tool.Execute(t.Context(), events[3].ToolInput)
	assertHistoricalError(err, context.Canceled, events[4].Error)
	if err := session.ConsumeRunFinished(); err != nil {
		t.Fatal(err)
	}
}

func TestReplayRunRejectsToolsCalledOutOfOrder(t *testing.T) {
	run, events := sessionFixture()
	statusStart, statusFinish := events[3], events[4]
	statusStart.ToolName, statusFinish.ToolName = "status", "status"
	statusStart.CallID, statusFinish.CallID = "tool-2", "tool-2"
	events = append(events[:5:5], statusStart, statusFinish, events[5])
	for i := range events {
		events[i].Sequence = uint64(i + 1)
	}
	run.LastSequence = uint64(len(events))
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}
	model, err := replay.NewReplayModel(session)
	if err != nil {
		t.Fatal(err)
	}
	status, err := replay.NewReplayToolExecutor("status", session)
	if err != nil {
		t.Fatal(err)
	}
	_, err = replay.ReplayRun(t.Context(), session, run.Input, func(json.RawMessage) error { return nil },
		func(ctx context.Context) (agentscope.Message, error) {
			if _, err := model.Generate(ctx, *events[1].ModelInput); err != nil {
				return agentscope.Message{}, err
			}
			// Both tools have the same arguments, so only the call order differs.
			_, err := status.Execute(ctx, statusStart.ToolInput)
			return agentscope.Message{}, err
		})
	failure := replayFailure(t, err, replay.ErrKindRequestMismatch, run.ID, 4)
	if diff := failure.Mismatch; diff == nil || diff.Field != "tool_name" || diff.CallKind != "tool" {
		t.Fatalf("wrong tool order diagnostic: %#v", failure)
	}
	assertReplayCursor(t, session, events[3])
}

func TestReplayAdapterValidationAndNilReceivers(t *testing.T) {
	run, events := sessionFixture()
	session, err := replay.NewSession(run, events)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := replay.NewReplayModel(nil); err == nil {
		t.Fatal("expected error for nil session")
	} else {
		replayFailure(t, err, replay.ErrKindInvalidRecording, "", 0)
	}
	for _, tc := range []struct {
		name    string
		tool    string
		session *replay.Session
	}{
		{"nil session", "lookup", nil},
		{"empty name", "", session},
		{"whitespace name", " \t", session},
		{"surrounding whitespace", " lookup ", session},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := replay.NewReplayToolExecutor(tc.tool, tc.session)
			replayFailure(t, err, replay.ErrKindInvalidRecording, "", 0)
		})
	}

	var nilModel *replay.ReplayModel
	_, err = nilModel.Generate(t.Context(), *events[1].ModelInput)
	replayFailure(t, err, replay.ErrKindInvalidRecording, "", 0)

	var nilTool *replay.ReplayToolExecutor
	_, err = nilTool.Execute(t.Context(), events[3].ToolInput)
	replayFailure(t, err, replay.ErrKindInvalidRecording, "", 0)
}
