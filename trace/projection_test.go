package trace_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/trace"
)

func frozen(t *testing.T, name string) []as.ExecutionEvent {
	t.Helper()
	b, err := os.ReadFile("../testdata/snapshots/v2-" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Payload []as.ExecutionEvent }
	if err = json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	return file.Payload
}

func TestLegacyEquivalence(t *testing.T) {
	for _, path := range []string{"snapshots/snapshot-v1", "diff/diff-baseline", "diff/diff-candidate", "regression/replay-stock"} {
		f, err := os.Open("../testdata/" + path + ".json")
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := (snapshotfile.Loader{}).Load(t.Context(), f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		old, err := buildLegacy(loaded.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		got, err := inspect.Build(loaded.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		a, _ := json.Marshal(old)
		b, _ := json.Marshal(got)
		if !reflect.DeepEqual(old, got) || !reflect.DeepEqual(old.Summary(), got.Summary()) || !bytes.Equal(a, b) {
			t.Fatal(path)
		}
	}
}

func TestSDKProjection(t *testing.T) {
	for _, name := range []string{"sync", "interleaved", "failed", "partial"} {
		ev := frozen(t, name)
		tr, err := trace.FromEvents(ev[0].RunID, ev)
		if err != nil {
			t.Fatal(err)
		}
		switch name {
		case "sync":
			if tr.Steps[1].SourceModelCallID != tr.Steps[0].CallID || tr.Steps[1].DeclarationIndex == nil || tr.Steps[2].ToolKey != "direct" {
				t.Fatal("lost origin")
			}
			tr.Steps[1].Arguments[0] = '!'
			if tr.Steps[0].Response.Message.ToolCalls[0].Arguments[0] != '{' {
				t.Fatal("aliased arguments")
			}
		case "interleaved":
			if len(tr.Steps) != 6 || len(tr.Steps[0].Frames) != 4 || len(tr.Steps[1].Frames) != 4 {
				t.Fatal("lost empty or interleaved frames")
			}
		case "failed":
			if tr.Steps[0].Failure == nil || tr.Steps[0].Response != nil || len(tr.Steps[0].Frames) != 3 {
				t.Fatal("lost failed prefix")
			}
		case "partial":
			if tr.Outcome != nil || tr.Steps[0].End != nil {
				t.Fatal("invented endpoint")
			}
		}
		ev[1].EventID = ev[0].EventID
		if _, err := trace.FromEvents(ev[0].RunID, ev); !errors.Is(err, as.ErrReplayIntegrity) {
			t.Fatal(err)
		}
	}
}

// Independent v1 oracle from the pre-R1 implementation.
func buildLegacy(snapshot recording.Snapshot) (inspect.Trace, error) {
	if err := snapshot.Validate(); err != nil {
		return inspect.Trace{}, err
	}
	trace := inspect.Trace{Run: snapshot.Run.Clone(), Steps: make([]inspect.Step, 0)}
	pending := make(map[string]int)
	for _, event := range snapshot.Events {
		switch event.Kind {
		case recording.EventModelCallStarted, recording.EventToolCallStarted:
			event := event.Clone()
			kind := inspect.ModelStep
			if event.Kind == recording.EventToolCallStarted {
				kind = inspect.ToolStep
			}
			pending[event.CallID] = len(trace.Steps)
			trace.Steps = append(trace.Steps, inspect.Step{Kind: kind, CallID: event.CallID, StartedSequence: event.Sequence, StartedAt: event.At,
				ModelInput: event.ModelInput, ToolName: event.ToolName, ToolInput: event.ToolInput})
		case recording.EventModelCallFinished, recording.EventToolCallFinished:
			event := event.Clone()
			step := &trace.Steps[pending[event.CallID]]
			step.FinishedSequence, step.FinishedAt = &event.Sequence, &event.At
			step.ModelOutput, step.ToolOutput, step.Error = event.ModelOutput, event.ToolOutput, event.Error
			delete(pending, event.CallID)
		}
	}
	return trace, nil
}
