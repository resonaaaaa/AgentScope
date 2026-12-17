package snapshotfile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/recording"
)

type Format string

const (
	ReplaySnapshot   Format = "agentscope.replay-snapshot"
	DiagnosticExport Format = "agentscope.diagnostic-export"
	SchemaVersion           = "1.0.0"
)

// MaxFileBytes is the maximum encoded size of a snapshot file, including whitespace.
const MaxFileBytes = 16 << 20

var ErrInvalidFile = errors.New("invalid snapshot file")
var ErrCredentials = errors.New("snapshot contains credentials")

// ErrFileTooLarge indicates that a snapshot file exceeds MaxFileBytes.
var ErrFileTooLarge = fmt.Errorf("snapshot file exceeds the %d-byte limit", MaxFileBytes)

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

// envelope is the top-level structure of a snapshot file.
type envelope struct {
	Format        Format          `json:"format"`
	SchemaVersion string          `json:"schema_version"`
	Payload       json.RawMessage `json:"payload"`
	Integrity     integrity       `json:"integrity"`
}

// integrity describes the hash of the payload and its algorithm.
type integrity struct {
	Algorithm string `json:"algorithm"`
	Digest    string `json:"digest"`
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

// payloadDigest computes a SHA-256 digest of the snapshot payload, including the format and schema version.
func payloadDigest(format Format, version string, payload []byte) (string, error) {
	hash := sha256.New()
	_, _ = hash.Write([]byte("agentscope.snapshot.integrity.v1"))
	for _, part := range [][]byte{[]byte(format), []byte(version), payload} {
		if uint64(len(part)) > math.MaxUint32 {
			return "", errors.New("integrity segment exceeds uint32 length")
		}
		var prefix [4]byte
		binary.BigEndian.PutUint32(prefix[:], uint32(len(part)))
		_, _ = hash.Write(prefix[:])
		_, _ = hash.Write(part)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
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
	found, err := containsCredentials(decoder, "", credentials)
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

func writeVersion(dst io.Writer, format Format, version string, payload []byte) error {
	digest, err := payloadDigest(format, version, payload)
	if err != nil {
		return err
	}
	data, err := json.Marshal(envelope{Format: format, SchemaVersion: version, Payload: payload, Integrity: integrity{Algorithm: "sha256", Digest: digest}})
	if err != nil {
		return err
	}
	if len(data)+1 > MaxFileBytes {
		return ErrFileTooLarge
	}
	// Marshaling compact payloads with the same escaping preserves their hashed bytes.
	if err := verifyEncodedPayload(data, payload); err != nil {
		return err
	}
	n, err := dst.Write(append(data, '\n'))
	if err == nil && n != len(data)+1 {
		return io.ErrShortWrite
	}
	return err
}

func verifyEncodedPayload(data, payload []byte) error {
	var file envelope
	if err := json.Unmarshal(data, &file); err != nil {
		return err
	}
	if !bytes.Equal(file.Payload, payload) {
		return errors.New("encoded payload differs from integrity input")
	}
	return nil
}
