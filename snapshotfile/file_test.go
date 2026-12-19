// Tests the on-disk contract, Config and enum boundaries, size limits, stream failures, and payload protection.
package snapshotfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

func fixture() recording.Snapshot {
	start := time.Date(2026, 1, 1, 1, 2, 3, 123, time.FixedZone("test", 3600))
	finish := start.Add(time.Second)
	output := &agentscope.Message{Role: agentscope.RoleAssistant, Content: strings.Repeat("轨迹", 20)}
	run := recording.Run{ID: "run-file", AgentType: "demo", AgentVersion: "v1", Config: json.RawMessage("null"),
		StartedAt: start, FinishedAt: &finish, Status: recording.RunSucceeded, RecordingStatus: recording.RecordingComplete, LastSequence: 4, Output: output}
	events := []recording.ExecutionEvent{
		{Kind: recording.EventRunStarted},
		{Kind: recording.EventToolCallStarted, CallID: "tool-1", ToolName: "query", ToolInput: json.RawMessage(`{"n":9007199254740993,"order":[1.0,1]}`)},
		{Kind: recording.EventToolCallFinished, CallID: "tool-1", ToolName: "query", ToolOutput: json.RawMessage("null")},
		{Kind: recording.EventRunFinished, At: finish, Output: output},
	}
	for i := range events {
		events[i].RunID = run.ID
		events[i].Sequence = uint64(i + 1)
		if events[i].At.IsZero() {
			events[i].At = start
		}
	}
	return recording.Snapshot{Run: run, Events: events}
}

func TestReplaySnapshotRoundTrip(t *testing.T) {
	for _, tt := range []struct {
		name   string
		config json.RawMessage
	}{
		{"absent config", nil},
		{"JSON null", json.RawMessage("null")},
		{"empty JSON object", json.RawMessage("{}")},
		{"empty JSON array", json.RawMessage("[]")},
		{"populated JSON array", json.RawMessage(`[1.0,{"arbitrary":true}]`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := fixture()
			s.Run.Config = tt.config
			var dst bytes.Buffer
			if err := WriteReplaySnapshot(&dst, s); err != nil {
				t.Fatal(err)
			}
			loaded, err := (Loader{}).Load(t.Context(), &dst)
			if err != nil {
				t.Fatal(err)
			}
			got := loaded.Snapshot
			if (got.Run.Config == nil) != (tt.config == nil) || !bytes.Equal(got.Run.Config, tt.config) {
				t.Fatalf("config = %#v, want %#v", got.Run.Config, tt.config)
			}
			if loaded.Format != ReplaySnapshot || loaded.Diagnostic != nil || got.Run.LastSequence != 4 ||
				string(got.Events[1].ToolInput) != string(s.Events[1].ToolInput) || string(got.Events[2].ToolOutput) != "null" ||
				got.Run.Output.Content != s.Run.Output.Content || !got.Run.StartedAt.Equal(s.Run.StartedAt) || got.Run.StartedAt.Location() != time.UTC {
				t.Fatal("round trip changed the snapshot")
			}
		})
	}
}

func TestIntegrityVector(t *testing.T) {
	const want = "6c1e42f1d612ae6c0bf0069678dad83ac7c7fd994edbf192b5191ab9ca787475"
	if got, err := payloadDigest(ReplaySnapshot, "1.0.0", []byte("{}")); err != nil || got != want {
		t.Fatalf("digest=%s error=%v", got, err)
	}
}

func TestLoadVersionOneSample(t *testing.T) {
	file, err := os.Open("../testdata/snapshots/snapshot-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	loaded, err := (Loader{}).Load(t.Context(), file)
	if err != nil || loaded.Format != ReplaySnapshot || loaded.Snapshot.Run.LastSequence != 2 {
		t.Fatalf("versioned sample failed to load: %v", err)
	}
}

func TestLoaderFileSizeLimit(t *testing.T) {
	var valid bytes.Buffer
	if err := WriteReplaySnapshot(&valid, fixture()); err != nil {
		t.Fatal(err)
	}
	basePadding := MaxFileBytes - valid.Len()
	spaces := strings.Repeat(" ", basePadding+2)
	t.Run("exactly at limit", func(t *testing.T) {
		src := io.MultiReader(bytes.NewReader(valid.Bytes()), strings.NewReader(spaces[:basePadding]))
		loaded, err := (Loader{}).Load(t.Context(), src)
		if err != nil || loaded.Format != ReplaySnapshot {
			t.Fatalf("load at limit: format = %q, error = %v", loaded.Format, err)
		}
	})
	t.Run("over limit stops reading", func(t *testing.T) {
		padding := strings.NewReader(spaces)
		src := io.MultiReader(bytes.NewReader(valid.Bytes()), padding)
		loaded, err := (Loader{}).Load(t.Context(), src)
		if !errors.Is(err, ErrFileTooLarge) || loaded.Format != "" || loaded.Snapshot.Run.ID != "" {
			t.Fatalf("load over limit: format = %q, error = %v", loaded.Format, err)
		}
		if padding.Len() != 1 {
			t.Fatalf("remaining bytes = %d, want 1", padding.Len())
		}
		padding.Reset(spaces)
		src = io.MultiReader(bytes.NewReader(valid.Bytes()), padding)
		if sdk, err := LoadSDKSnapshot(t.Context(), src); !errors.Is(err, ErrFileTooLarge) || sdk != nil || padding.Len() != 1 {
			t.Fatalf("SDK must enforce the read limit before version checks: remaining=%d, err=%v", padding.Len(), err)
		}
	})
}

func TestLoaderRejectsMalformedFiles(t *testing.T) {
	original := fixture()
	var valid bytes.Buffer
	if err := WriteReplaySnapshot(&valid, original); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name     string
		old, new string
		resign   bool
	}{
		{"format", string(ReplaySnapshot), "bogus", false},
		{"version", `"1.0.0"`, `"1.0.1"`, false},
		{"payload mutation", `"n":9007199254740993`, `"n":9007199254740992`, false},
		{"protected whitespace", `"run":{"id"`, `"run": {"id"`, false},
		{"duplicate top level", `"format":`, `"format":"fake","format":`, false},
		{"unknown run key", `"input":""`, `"input":"","mystery":1`, true},
		{"duplicate required field", `"input":""`, `"input":"other","input":""`, true},
		{"case change", `"input":""`, `"Input":""`, true},
		{"missing empty input", `"input":"",`, "", true},
		{"null input", `"input":""`, `"input":null`, true},
		{"null payload", `"payload":{}`, `"payload":null`, true},
		{"kind mismatch", `"tool_input":`, `"wrong_input":`, true},
		{"wrong payload type", `"n":9007199254740993`, `"n":{}`, false},
		{"bad time", `"2026-01-01T00:02:03.000000123Z"`, `"2026-01-01T00:02:03+25:01"`, true},
		{"sequence gap", `"sequence":3`, `"sequence":9`, true},
		{"call ID mismatch", `"tool-1","at":`, `"different","at":`, true},
		{"nested case change", `"role":"assistant"`, `"Role":"assistant"`, true},
		{"nested wrong type", `"role":"assistant"`, `"role":1`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := bytes.Replace(valid.Bytes(), []byte(tt.old), []byte(tt.new), 1)
			if bytes.Equal(data, valid.Bytes()) {
				t.Fatal("mutation did not change the fixture")
			}
			if tt.resign {
				var file envelope
				if err := json.Unmarshal(data, &file); err != nil {
					t.Fatal(err)
				}
				file.Integrity.Digest, _ = payloadDigest(file.Format, file.SchemaVersion, file.Payload)
				data, _ = json.Marshal(file)
			}
			loaded, err := (Loader{}).Load(t.Context(), bytes.NewReader(data))
			if !errors.Is(err, ErrInvalidFile) || loaded.Snapshot.Run.ID != "" {
				t.Fatalf("loaded corrupt file: %v", err)
			}
		})
	}
	if _, err := (Loader{}).Load(t.Context(), strings.NewReader(valid.String()+"{}")); !errors.Is(err, ErrInvalidFile) {
		t.Fatal(err)
	}
}

func TestModelToolChoiceEnum(t *testing.T) {
	for _, tt := range []struct {
		parameters string
		valid      bool
	}{
		{`{}`, true},
		{`{"tool_choice":"none"}`, true},
		{`{"tool_choice":"auto"}`, true},
		{`{"tool_choice":"required"}`, true},
		{`{"tool_choice":"always"}`, false},
		{`{"tool_choice":"AUTO"}`, false},
		{`{"tool_choice":""}`, false},
		{`{"tool_choice":null}`, false},
		{`{"tool_choice":1}`, false},
	} {
		payload := `{"model_input":{"model":"demo","messages":[],"parameters":` + tt.parameters + `}}`
		err := checkEventPayload(recording.EventModelCallStarted, json.RawMessage(payload))
		if (err == nil) != tt.valid || (err != nil && !strings.Contains(err.Error(), "tool_choice")) {
			t.Errorf("parameters %s: error = %v, want valid = %t", tt.parameters, err, tt.valid)
		}
	}
}

func TestModelFinishReasonEnum(t *testing.T) {
	for _, tt := range []struct {
		field string
		valid bool
	}{
		{`,"finish_reason":"stop"`, true},
		{`,"finish_reason":"tool_calls"`, true},
		{`,"finish_reason":"length"`, true},
		{`,"finish_reason":"end_turn"`, false},
		{`,"finish_reason":"STOP"`, false},
		{`,"finish_reason":""`, false},
		{`,"finish_reason":null`, false},
		{`,"finish_reason":1`, false},
		{``, false},
	} {
		payload := `{"model_output":{"message":{"role":"assistant"}` + tt.field + `}}`
		err := checkEventPayload(recording.EventModelCallFinished, json.RawMessage(payload))
		if (err == nil) != tt.valid || (err != nil && !strings.Contains(err.Error(), "finish_reason")) {
			t.Errorf("payload %s: error = %v, want valid = %t", payload, err, tt.valid)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestWritersRejectNonNilEmptyConfig(t *testing.T) {
	s := fixture()
	s.Run.Config = json.RawMessage{}
	t.Run("replay", func(t *testing.T) {
		var dst bytes.Buffer
		err := WriteReplaySnapshot(&dst, s)
		if !errors.Is(err, recording.ErrInvalidRecording) || dst.Len() != 0 {
			t.Fatalf("write with empty Config: %d bytes, error = %v", dst.Len(), err)
		}
	})
	t.Run("diagnostic", func(t *testing.T) {
		var dst bytes.Buffer
		err := WriteDiagnosticExport(&dst, s, DiagnosticOptions{})
		if !errors.Is(err, recording.ErrInvalidRecording) || dst.Len() != 0 {
			t.Fatalf("write with empty Config: %d bytes, error = %v", dst.Len(), err)
		}
	})
}

func TestWriterFileSizeLimit(t *testing.T) {
	s := fixture()
	s.Run.Input = strings.Repeat("x", MaxFileBytes)
	var dst bytes.Buffer
	err := WriteReplaySnapshot(&dst, s)
	if !errors.Is(err, ErrFileTooLarge) || dst.Len() != 0 {
		t.Fatalf("write over limit: %d bytes, error = %v", dst.Len(), err)
	}
}

func TestWritersValidateBeforeWriting(t *testing.T) {
	s := fixture()
	s.Run.Config = json.RawMessage(`{"api_key":"supplied-value","api_key":""}`)
	var dst bytes.Buffer
	if err := WriteReplaySnapshot(&dst, s); err == nil || dst.Len() != 0 {
		t.Fatalf("wrote invalid replay snapshot: %v", err)
	}
	if err := WriteReplaySnapshot(shortWriter{}, fixture()); !errors.Is(err, io.ErrShortWrite) {
		t.Fatal(err)
	}
	invalid := DiagnosticOptions{Redaction: RedactionPolicy{Rules: []RedactionRule{{Target: "run.output", Path: "$['role']"}}}}
	if err := WriteDiagnosticExport(&dst, fixture(), invalid); err == nil || dst.Len() != 0 {
		t.Fatalf("wrote invalid diagnostic: %v", err)
	}
}

func TestDiagnosticProtection(t *testing.T) {
	s := fixture()
	s.Run.Input = "Authorization: Bearer test-only-token"
	s.Run.Config = json.RawMessage(`{"DEEPSEEK_API_KEY":"fake-sensitive","rows":[{"secret_code":"changed","keep":true},{"secret_code":"kept","keep":false}]}`)
	s.Events[1].ToolInput = json.RawMessage(`{"note":"这是需要限制的工具字段内容","private":{"n":5,"b":true,"s":"hidden","z":null}}`)
	max := 24
	options := DiagnosticOptions{MaxTextBytes: &max,
		Redaction: RedactionPolicy{Rules: []RedactionRule{{Target: "run.config", Path: "$.rows[?(@.keep == true)].secret_code"}, {Target: "tool.input", Path: "$.private"}, {Target: "tool.input", Path: "$.private"}}},
		Truncate:  []RedactionRule{{Target: "tool.input", Path: "$.note"}},
	}
	var dst bytes.Buffer
	original := append([]byte(nil), s.Events[1].ToolInput...)
	if err := WriteDiagnosticExport(&dst, s, options); err != nil {
		t.Fatal(err)
	}
	output := dst.String()
	for _, value := range []string{"test-only-token", "fake-sensitive", "changed", "hidden"} {
		if strings.Contains(output, value) {
			t.Fatal("diagnostic disclosed a protected value")
		}
	}
	loaded, err := (Loader{}).Load(t.Context(), &dst)
	if err != nil {
		t.Fatal(err)
	}
	got := loaded.Snapshot
	if loaded.Format != DiagnosticExport || loaded.Diagnostic == nil || len(loaded.Diagnostic.RedactedPaths) != 4 || len(loaded.Diagnostic.TruncatedPaths) != 3 ||
		got.Run.Output.Content != got.Events[3].Output.Content || len(got.Run.Output.Content) > max || !utf8.ValidString(got.Run.Output.Content) ||
		!strings.Contains(string(got.Events[1].ToolInput), `"private":{"b":false,"n":0,"s":"[REDACTED]","z":null}`) ||
		!bytes.Equal(s.Events[1].ToolInput, original) || s.Run.Output.Content == got.Run.Output.Content {
		t.Fatal("diagnostic did not preserve the snapshot or its protected field contract")
	}
}
