package trace

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func frozen(t *testing.T, name string) []as.ExecutionEvent {
	t.Helper()
	b, err := os.ReadFile("../../testdata/snapshots/v2-" + name + ".json")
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
		f, err := os.Open("../../testdata/" + path + ".json")
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := (snapshotfile.Loader{}).Load(t.Context(), f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		old, err := inspect.Build(loaded.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		tr, err := FromSnapshot(loaded.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		got := inspect.Trace{Run: *tr.Legacy, Steps: []inspect.Step{}}
		for _, s := range tr.Steps {
			v := inspect.Step{Kind: inspect.StepKind(s.Kind), CallID: s.CallID, StartedSequence: s.Start.Sequence, StartedAt: s.Start.At, ModelInput: s.Request, ModelOutput: s.Response, ToolName: s.Name, ToolInput: s.Arguments, ToolOutput: s.Output, Error: s.LegacyError}
			if s.End != nil {
				v.FinishedAt = &s.End.At
				v.FinishedSequence = &s.End.Sequence
			}
			got.Steps = append(got.Steps, v)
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
		tr, err := FromEvents(ev[0].RunID, ev)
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
		if _, err := FromEvents(ev[0].RunID, ev); !errors.Is(err, as.ErrReplayIntegrity) {
			t.Fatal(err)
		}
	}
}
