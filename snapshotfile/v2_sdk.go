package snapshotfile

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/resonaaaaa/AgentScope/internal/protection"
	"io"
	"slices"
	"strings"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

const SDKSchemaVersion = "2.0.0"

// SDKSnapshot is a read-only source for independent Replay runs.
type SDKSnapshot struct{ events []agentscope.ExecutionEvent }

// RunID returns the validated source identity for offline inspection.
func (s *SDKSnapshot) RunID() string {
	if s == nil || len(s.events) == 0 {
		return ""
	}
	return s.events[0].RunID
}

func (s *SDKSnapshot) Snapshot(ctx context.Context, id string) ([]agentscope.ExecutionEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.events) == 0 || s.events[0].RunID != id {
		return nil, agentscope.ErrReplayIntegrity
	}
	events := slices.Clone(s.events)
	for i, e := range events {
		events[i].Payload = slices.Clone(e.Payload)
	}
	return events, nil
}

func WriteSDKSnapshot(dst io.Writer, events []agentscope.ExecutionEvent, credentials ...string) error {
	if dst == nil || len(events) == 0 {
		return ErrInvalidFile
	}
	if err := agentscope.ValidateEvents(events[0].RunID, events); err != nil {
		return err
	}
	payload, err := json.Marshal(events)
	if err != nil {
		return err
	}
	if len(payload) > MaxFileBytes {
		return ErrFileTooLarge
	}
	check := func(raw []byte) error {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		found, err := protection.ContainsCredentials(d, "", credentials)
		if found {
			return ErrCredentials
		}
		return err
	}
	if err := check(payload); err != nil {
		return err
	}
	// Event payloads and exact tool arguments are byte slices on the wire.
	// Scan decoded values too, including fragmented content from interrupted calls.
	type part struct {
		call  string
		index int
	}
	parts := map[part]*strings.Builder{}
	appendPart := func(key part, value string) {
		if parts[key] == nil {
			parts[key] = new(strings.Builder)
		}
		parts[key].WriteString(value)
	}
	for _, e := range events {
		if err := check(e.Payload); err != nil {
			return err
		}
		switch e.Kind {
		case agentscope.EventToolCallStarted:
			var tool struct{ Arguments []byte }
			if err := json.Unmarshal(e.Payload, &tool); err != nil {
				return err
			}
			if err := check(tool.Arguments); err != nil {
				return err
			}
		case agentscope.EventModelStreamChunk:
			var chunk agentscope.Chunk
			if err := json.Unmarshal(e.Payload, &chunk); err != nil {
				return err
			}
			appendPart(part{e.CallID, -1}, chunk.Delta.Content)
			for _, d := range chunk.Delta.ToolCalls {
				appendPart(part{e.CallID, d.Index}, d.ArgumentsDelta)
			}
		}
	}
	for _, b := range parts {
		if protection.Sensitive(b.String(), credentials) {
			return ErrCredentials
		}
		if raw := []byte(b.String()); json.Valid(raw) {
			if err := check(raw); err != nil {
				return err
			}
		}
	}
	return writeVersion(dst, ReplaySnapshot, SDKSchemaVersion, payload)
}

func LoadSDKSnapshot(ctx context.Context, src io.Reader) (*SDKSnapshot, error) {
	if src == nil || ctx == nil {
		return nil, ErrInvalidFile
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(src, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileBytes {
		return nil, ErrFileTooLarge
	}
	var file envelope
	if json.Unmarshal(data, &file) != nil || file.Format != ReplaySnapshot || file.SchemaVersion != SDKSchemaVersion {
		return nil, ErrInvalidFile
	}
	digest, err := payloadDigest(file.Format, file.SchemaVersion, file.Payload)
	if err != nil || file.Integrity != (integrity{"sha256", digest}) {
		return nil, ErrInvalidFile
	}
	var s SDKSnapshot
	if json.Unmarshal(file.Payload, &s.events) != nil || len(s.events) == 0 {
		return nil, ErrInvalidFile
	}
	// Require the exact SDK encoding to reject duplicate, omitted and unknown fields.
	file.Payload, err = json.Marshal(s.events)
	if err != nil {
		return nil, ErrInvalidFile
	}
	canonical, err := json.Marshal(file)
	if err != nil || !bytes.Equal(bytes.TrimSpace(data), canonical) {
		return nil, ErrInvalidFile
	}
	if err = agentscope.ValidateEvents(s.events[0].RunID, s.events); err != nil {
		return nil, err
	}
	return &s, ctx.Err()
}
