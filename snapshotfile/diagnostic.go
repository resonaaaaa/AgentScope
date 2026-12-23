package snapshotfile

import (
	"bytes"
	"encoding/json"
	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/analysis/inspect"
	"github.com/resonaaaaa/AgentScope/trace"
	"io"
)

// Diagnostics contain only structural observations. No text, identifiers or embedded events.
func WriteDiagnostic(dst io.Writer, events []agentscope.ExecutionEvent) error {
	if dst == nil || len(events) == 0 {
		return ErrInvalidFile
	}
	tr, err := trace.FromEvents(events[0].RunID, events)
	if err != nil {
		return err
	}
	report := inspect.Describe(tr)
	for i := range report.Steps {
		report.Steps[i].Prefix = ""
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	return writeVersion(dst, DiagnosticExport, SDKSchemaVersion, data)
}

// Diagnostic files are display-only. Never return a SnapshotReader.
func ReadDiagnostic(src io.Reader) (inspect.Timeline, error) {
	var zero inspect.Timeline
	if src == nil {
		return zero, ErrInvalidFile
	}
	data, err := io.ReadAll(io.LimitReader(src, MaxFileBytes+1))
	if err != nil {
		return zero, err
	}
	if len(data) > MaxFileBytes {
		return zero, ErrFileTooLarge
	}
	var file envelope
	var report inspect.Timeline
	if json.Unmarshal(data, &file) != nil || file.Format != DiagnosticExport || file.SchemaVersion != SDKSchemaVersion || json.Unmarshal(file.Payload, &report) != nil {
		return zero, ErrInvalidFile
	}
	payload, err := json.Marshal(report)
	var canonical bytes.Buffer
	if err != nil || writeVersion(&canonical, DiagnosticExport, SDKSchemaVersion, payload) != nil || !bytes.Equal(bytes.TrimSpace(data), bytes.TrimSpace(canonical.Bytes())) {
		return zero, ErrInvalidFile
	}
	for _, c := range report.Steps {
		if c.Prefix != "" {
			return zero, ErrInvalidFile
		}
	}
	return report, nil
}
