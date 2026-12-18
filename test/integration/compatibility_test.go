package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestCompatibilityManifest(t *testing.T) {
	t.Chdir("../..")
	data, err := os.ReadFile("testdata/compatibility.sha256")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		digest, path, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if !ok {
			t.Fatal(line)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
			t.Errorf("changed bytes: %s", path)
		}
	}
}

func TestFrozenSDKHistory(t *testing.T) {
	for _, name := range []string{"sync", "interleaved", "failed", "partial"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			data, err := os.ReadFile("../../testdata/snapshots/v2-" + name + ".json")
			if err != nil {
				t.Fatal(err)
			}
			var file struct{ Payload []as.ExecutionEvent }
			if err := json.Unmarshal(data, &file); err != nil {
				t.Fatal(err)
			}
			events := file.Payload
			id := events[0].RunID
			src, err := snapshotfile.LoadSDKSnapshot(ctx, bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			store := new(recording.InMemoryRecorder).SDK()
			for _, e := range events {
				if err := store.Append(ctx, e); err != nil {
					t.Fatal(err)
				}
			}
			for _, reader := range []as.SnapshotReader{src, store} {
				got, err := reader.Snapshot(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				var out bytes.Buffer
				if err := snapshotfile.WriteSDKSnapshot(&out, got); err != nil || !bytes.Equal(data, out.Bytes()) {
					t.Fatalf("round trip: %v", err)
				}
				s, r := sdkRun(t, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: reader}, id)
				if name == "sync" {
					req := as.ModelRequest{Tools: []as.ToolDefinition{{Name: "calc", Parameters: []byte("{}")}}}
					resp, ref, err := r.ModelCall(ctx, req, nil, as.ModelCallOptions{InvocationKey: "plan"})
					if err != nil {
						t.Fatal(err)
					}
					if _, err = r.ExecuteTool(ctx, ref, resp.Message.ToolCalls[0], nil); err != nil {
						t.Fatal(err)
					}
				} else if name == "partial" {
					_, _, err = r.StreamModelCall(ctx, as.ModelRequest{}, nil, as.ModelCallOptions{InvocationKey: "interrupted"})
					if !errors.Is(err, as.ErrRecordingIntegrity) {
						t.Fatal(err)
					}
				}
				finishSDK(t, s, r)
			}
			if name == "sync" {
				orphan := append([]as.ExecutionEvent(nil), events...)
				orphan[1].CallID, orphan[2].CallID = "another-model", "another-model"
				if !errors.Is(as.ValidateEvents(id, orphan), as.ErrReplayIntegrity) {
					t.Fatal("missing source model accepted")
				}
			}
			events[1].EventID = events[0].EventID
			if !errors.Is(as.ValidateEvents(id, events), as.ErrReplayIntegrity) {
				t.Fatal("duplicate event accepted")
			}
		})
	}
}
