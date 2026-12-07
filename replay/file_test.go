// Tests that only validated Replay Snapshot files can open a replay session.
package replay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestFileSessionFormatGate(t *testing.T) {
	run, events := sessionFixture()
	run.AgentType, run.AgentVersion = "demo", "v1"
	s := recording.Snapshot{Run: run, Events: events}
	var data bytes.Buffer
	if err := snapshotfile.WriteReplaySnapshot(&data, s); err != nil {
		t.Fatal(err)
	}
	session, err := replay.OpenFileSession(t.Context(), snapshotfile.Loader{}, &data)
	if err != nil {
		t.Fatal(err)
	}
	if session.Run().ID != run.ID {
		t.Fatal("unexpected run ID")
	}
	model, err := replay.NewReplayModel(session)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := replay.NewReplayToolExecutor(events[3].ToolName, session)
	if err != nil {
		t.Fatal(err)
	}
	result, err := replay.ReplayRun(t.Context(), session, run.Input, func(json.RawMessage) error { return nil },
		func(ctx context.Context) (agentscope.Message, error) {
			if _, err := model.Generate(ctx, *events[1].ModelInput); err != nil {
				return agentscope.Message{}, err
			}
			if _, err := tool.Execute(ctx, events[3].ToolInput); err != nil {
				return agentscope.Message{}, err
			}
			return *run.Output, nil
		})
	if err != nil || result.AgentErr != nil || result.Output.Content != run.Output.Content {
		t.Fatalf("offline file replay failed: %v", err)
	}
	if err := snapshotfile.WriteDiagnosticExport(&data, s, snapshotfile.DiagnosticOptions{}); err != nil {
		t.Fatal(err)
	}
	session, err = replay.OpenFileSession(t.Context(), snapshotfile.Loader{}, &data)
	var failure *replay.ReplayError
	if session != nil || !errors.As(err, &failure) || failure.Kind != replay.ErrKindInvalidRecording {
		t.Fatalf("diagnostic opened as replay: %v", err)
	}
}
