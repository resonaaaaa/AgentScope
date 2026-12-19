package snapshotfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

func sdkFixture(t *testing.T) []agentscope.ExecutionEvent {
	t.Helper()
	events := []agentscope.ExecutionEvent{
		{RunID: "sample", EventID: "start", Sequence: 1, Kind: agentscope.EventRunStarted, At: time.Unix(1, 0).UTC()},
		{RunID: "sample", EventID: "end", Sequence: 2, Kind: agentscope.EventRunFinished, At: time.Unix(2, 0).UTC()},
	}
	for i, value := range []any{agentscope.RunOptions{}, agentscope.RunOutcome{Status: agentscope.RunStatusSucceeded}} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		events[i].Payload = data
	}
	return events
}

// Hash the entire encoded file, including the envelope and final newline.
func TestSnapshotWireCompatibility(t *testing.T) {
	events := sdkFixture(t)
	for _, tc := range []struct {
		name, digest string
		write        func(io.Writer) error
	}{
		{"replay", "2aef336f91231b6d850a1da4031688ccfe78b9899cd5e222d78546d95d1e9ce1", func(w io.Writer) error { return WriteReplaySnapshot(w, fixture()) }},
		{"diagnostic", "05ce4d781d82e615e17928d04f3635301bf1440392cfeed265c0677b6104674d", func(w io.Writer) error { return WriteDiagnosticExport(w, fixture(), DiagnosticOptions{}) }},
		{"sdk", "22c94beaa3b41a73e740beb38fe39ec35a3bf7c57e82ee118a827ec8b2080673", func(w io.Writer) error { return WriteSDKSnapshot(w, events) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tc.write(&buf); err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(buf.Bytes())); got != tc.digest {
				t.Errorf("file SHA256 %s", got)
			}
			_, v1 := (Loader{}).Load(t.Context(), bytes.NewReader(buf.Bytes()))
			_, v2 := LoadSDKSnapshot(t.Context(), bytes.NewReader(buf.Bytes()))
			if tc.name == "sdk" {
				v1, v2 = v2, v1
			}
			if v1 != nil || !errors.Is(v2, ErrInvalidFile) {
				t.Fatalf("own reader: %v, other reader: %v", v1, v2)
			}
		})
	}
}

func TestSDKSnapshotIsolationAndIntegrity(t *testing.T) {
	events := sdkFixture(t)
	var buf bytes.Buffer
	if err := WriteSDKSnapshot(&buf, events); err != nil {
		t.Fatal(err)
	}
	source, err := LoadSDKSnapshot(t.Context(), bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	first, err := source.Snapshot(t.Context(), "sample")
	if err != nil {
		t.Fatal(err)
	}
	first[0].Payload[0] = '!'
	again, err := source.Snapshot(t.Context(), "sample")
	if err != nil || !bytes.Equal(again[0].Payload, events[0].Payload) {
		t.Fatal("reader exposed mutable evidence", err)
	}
	for _, bad := range [][]byte{
		bytes.Replace(buf.Bytes(), []byte("sample"), []byte("edited"), 1),
		bytes.Replace(buf.Bytes(), []byte(`{"format":`), []byte(`{"extra":0,"format":`), 1),
		bytes.Replace(buf.Bytes(), []byte(`"schema_version":`), []byte(`"schema_version":"2.0.0","schema_version":`), 1),
	} {
		if _, err := LoadSDKSnapshot(t.Context(), bytes.NewReader(bad)); !errors.Is(err, ErrInvalidFile) {
			t.Fatalf("invalid file: %v", err)
		}
	}
}
