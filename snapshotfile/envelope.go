package snapshotfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
)

type Format string

const (
	ReplaySnapshot   Format = "agentscope.replay-snapshot"
	DiagnosticExport Format = "agentscope.diagnostic-export"
	SDKSchemaVersion        = "3.0.0"
)

// MaxFileBytes is the maximum encoded size of a snapshot file, including whitespace.
const MaxFileBytes = 16 << 20

var ErrInvalidFile = errors.New("invalid snapshot file or unsupported version; re-record with this SDK")
var ErrCredentials = errors.New("snapshot contains credentials")

// ErrFileTooLarge indicates that a snapshot file exceeds MaxFileBytes.
var ErrFileTooLarge = fmt.Errorf("snapshot file exceeds the %d-byte limit", MaxFileBytes)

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

// payloadDigest computes a SHA-256 digest of the snapshot payload, including the format and schema version.
func payloadDigest(format Format, version string, payload []byte) (string, error) {
	hash := sha256.New()
	_, _ = hash.Write([]byte("agentscope.snapshot.integrity.v3"))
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
