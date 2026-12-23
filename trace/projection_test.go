package trace_test

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/trace"
)

func frozen(t *testing.T, name string) []as.ExecutionEvent {
	t.Helper()
	b, err := os.ReadFile("../testdata/snapshots/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct{ Payload []as.ExecutionEvent }
	if err = json.Unmarshal(b, &file); err != nil {
		t.Fatal(err)
	}
	return file.Payload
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
