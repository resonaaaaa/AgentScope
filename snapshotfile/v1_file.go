package snapshotfile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/resonaaaaa/AgentScope/internal/protection"
	"io"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/recording"
)

// LoadedSnapshot keeps file metadata separate from the recording.
type LoadedSnapshot struct {
	Snapshot   recording.Snapshot
	Format     Format
	Diagnostic *DiagnosticMetadata
}

// DiagnosticMetadata describes the redaction and truncation applied to a diagnostic export.
type DiagnosticMetadata struct {
	PolicyVersion  string          `json:"policy_version"`
	MaxTextBytes   int             `json:"max_text_bytes"`
	RedactedPaths  []ProcessedPath `json:"redacted_paths"`
	TruncatedPaths []ProcessedPath `json:"truncated_paths"`
}

// ProcessedPath describes a path that was redacted or truncated.
type ProcessedPath struct {
	Target string `json:"target"`
	Path   string `json:"path"`
}

// Loader reads and validates snapshot files.
type Loader struct{}

func (Loader) Load(ctx context.Context, src io.Reader) (LoadedSnapshot, error) {
	if ctx == nil || src == nil {
		return LoadedSnapshot{}, errors.New("snapshot load requires context and reader")
	}
	if err := ctx.Err(); err != nil {
		return LoadedSnapshot{}, err
	}
	data, err := io.ReadAll(io.LimitReader(src, MaxFileBytes+1))
	if err != nil {
		return LoadedSnapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return LoadedSnapshot{}, err
	}
	if len(data) > MaxFileBytes {
		return LoadedSnapshot{}, ErrFileTooLarge
	}
	loaded, err := load(data)
	if err != nil {
		return LoadedSnapshot{}, fmt.Errorf("%w: %w", ErrInvalidFile, err)
	}
	return loaded, nil
}

func load(data []byte) (LoadedSnapshot, error) {
	if !utf8.Valid(data) {
		return LoadedSnapshot{}, errors.New("invalid UTF-8")
	}
	if _, err := object(data, "format schema_version payload integrity", "", map[string]check{
		"integrity": shape("algorithm digest", "", nil),
	}); err != nil {
		return LoadedSnapshot{}, err
	}
	var file envelope
	if err := json.Unmarshal(data, &file); err != nil {
		return LoadedSnapshot{}, err
	}
	if file.Format != ReplaySnapshot && file.Format != DiagnosticExport {
		return LoadedSnapshot{}, errors.New("unsupported snapshot format")
	}
	if file.SchemaVersion != SchemaVersion {
		return LoadedSnapshot{}, errors.New("unsupported snapshot schema version")
	}
	if file.Integrity.Algorithm != "sha256" || len(file.Integrity.Digest) != 64 {
		return LoadedSnapshot{}, errors.New("invalid integrity metadata")
	}
	digest, err := payloadDigest(file.Format, file.SchemaVersion, file.Payload)
	if err != nil {
		return LoadedSnapshot{}, err
	}
	if file.Integrity.Digest != digest {
		return LoadedSnapshot{}, errors.New("snapshot integrity digest mismatch")
	}
	return decodePayload(file.Format, file.Payload)
}

func encodePayload(snapshot recording.Snapshot) ([]byte, error) {
	if err := snapshot.Validate(); err != nil {
		return nil, err
	}
	if snapshot.Run.LastSequence != 0 && snapshot.Run.LastSequence != uint64(len(snapshot.Events)) {
		return nil, fmt.Errorf("%w: event count does not match last sequence", recording.ErrInvalidRecording)
	}
	dto := payloadDTO{Run: toRunDTO(snapshot.Run), Events: make([]eventDTO, len(snapshot.Events))}
	for i, event := range snapshot.Events {
		var err error
		dto.Events[i], err = toEventDTO(event)
		if err != nil {
			return nil, fmt.Errorf("encode event %d: %w", i+1, err)
		}
	}
	return json.Marshal(dto)
}

func decodePayload(format Format, data []byte) (LoadedSnapshot, error) {
	required := "run events"
	if format == DiagnosticExport {
		required += " diagnostic"
	}
	if err := shape(required, "", map[string]check{
		"run": checkRun, "events": array(checkEvent), "diagnostic": checkMetadata,
	})(data); err != nil {
		return LoadedSnapshot{}, err
	}
	var dto payloadDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return LoadedSnapshot{}, err
	}
	snapshot := recording.Snapshot{Run: fromRunDTO(dto.Run), Events: make([]recording.ExecutionEvent, len(dto.Events))}
	snapshot.Run.LastSequence = uint64(len(dto.Events))
	for i, event := range dto.Events {
		var err error
		snapshot.Events[i], err = fromEventDTO(event)
		if err != nil {
			return LoadedSnapshot{}, fmt.Errorf("event %d payload: %w", i+1, err)
		}
	}
	if err := snapshot.Validate(); err != nil {
		return LoadedSnapshot{}, err
	}
	if dto.Diagnostic != nil {
		if err := validateMetadata(*dto.Diagnostic, data); err != nil {
			return LoadedSnapshot{}, err
		}
	}
	return LoadedSnapshot{Snapshot: snapshot, Format: format, Diagnostic: dto.Diagnostic}, nil
}

// WriteReplaySnapshot preserves execution data and refuses known credentials.
func WriteReplaySnapshot(dst io.Writer, snapshot recording.Snapshot, credentials ...string) error {
	payload, err := encodePayload(snapshot)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	found, err := protection.ContainsCredentials(decoder, "", credentials)
	if err != nil {
		return err
	}
	if found {
		return ErrCredentials
	}
	return writeEnvelope(dst, ReplaySnapshot, payload)
}

// WriteDiagnosticExport protects a copy before serializing the envelope.
func WriteDiagnosticExport(dst io.Writer, snapshot recording.Snapshot, options DiagnosticOptions) error {
	payload, err := protect(snapshot, options)
	if err != nil {
		return err
	}
	return writeEnvelope(dst, DiagnosticExport, payload)
}

// Redact produces the same validated view that a Diagnostic Export contains.
func Redact(snapshot recording.Snapshot, options DiagnosticOptions) (LoadedSnapshot, error) {
	payload, err := protect(snapshot, options)
	if err != nil {
		return LoadedSnapshot{}, err
	}
	return decodePayload(DiagnosticExport, payload)
}

func writeEnvelope(dst io.Writer, format Format, payload []byte) error {
	if dst == nil {
		return errors.New("snapshot writer is nil")
	}
	if _, err := decodePayload(format, payload); err != nil {
		return err
	}
	return writeVersion(dst, format, SchemaVersion, payload)
}
