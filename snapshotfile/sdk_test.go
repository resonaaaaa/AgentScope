package snapshotfile

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

func TestFormatGate(t *testing.T) {
	raw, err := os.ReadFile("../testdata/snapshots/sync.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0", "2.0.0"} {
		if _, err := LoadSDKSnapshot(t.Context(), bytes.NewReader(bytes.Replace(raw, []byte(SDKSchemaVersion), []byte(v), 1))); !errors.Is(err, ErrInvalidFile) {
			t.Fatal(err)
		}
	}
	raw[len(raw)-6] ^= 1
	if _, err := LoadSDKSnapshot(t.Context(), bytes.NewReader(raw)); err == nil {
		t.Fatal("accepted modified file")
	}
	diag, err := os.ReadFile("../testdata/snapshots/diagnostic.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSDKSnapshot(t.Context(), bytes.NewReader(diag)); err == nil {
		t.Fatal("diagnostic replay")
	}
	if _, err := ReadDiagnostic(bytes.NewReader(diag)); err != nil {
		t.Fatal(err)
	}
}
