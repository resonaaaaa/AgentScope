// Tests offline CLI inspection, exit codes, and atomic export replacement.
package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestInspectSnapshotWithoutDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv(dsnKey, "")
	t.Setenv("DEEPSEEK_API_KEY", "fixture-private-key")
	recorder := &recording.InMemoryRecorder{}
	ctx := t.Context()
	if err := recorder.StartRun(ctx, recording.Run{ID: "pending-run", AgentType: "demo", AgentVersion: "v1",
		Input: "credential fixture-private-key"}); err != nil {
		t.Fatal(err)
	}
	if err := recorder.Append(ctx, recording.ExecutionEvent{RunID: "pending-run", Kind: recording.EventToolCallStarted, CallID: "pending", ToolName: "lookup", ToolInput: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := recorder.Snapshot(ctx, "pending-run")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "snapshot.json")
	if err := atomicWrite(path, func(w io.Writer) error {
		return snapshotfile.WriteDiagnosticExport(w, snapshot, snapshotfile.DiagnosticOptions{Credentials: []string{"fixture-private-key"}})
	}); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		flags []string
		want  string
	}{{nil, "Step 2..- tool pending"}, {[]string{"--json"}, `"status":"pending"`}} {
		var out, errOut bytes.Buffer
		code := run(ctx, append([]string{"inspect", "snapshot", path}, tt.flags...), &out, &errOut)
		if code != 0 || !strings.Contains(out.String(), tt.want) || strings.Contains(out.String(), "fixture-private-key") {
			t.Fatalf("inspect exit=%d, stderr=%q", code, errOut.String())
		}
	}
	for _, tt := range []struct {
		args []string
		code int
	}{
		{[]string{"inspect", "snapshot", "missing.json"}, 3},
		{[]string{"inspect", "unknown", path}, 2},
		{[]string{"runs", "--limit=0"}, 2},
		{[]string{"runs"}, 2},
		{[]string{"export", "run", "pending-run"}, 2},
	} {
		if got := run(ctx, tt.args, io.Discard, io.Discard); got != tt.code {
			t.Errorf("%v exit=%d, want %d", tt.args, got, tt.code)
		}
	}
}

func TestAtomicExportKeepsOldFileOnFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snapshot.json")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("output failed")
	if err := atomicWrite(path, func(w io.Writer) error {
		if _, err := io.WriteString(w, "partial"); err != nil {
			return err
		}
		return failed
	}); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "original" {
		t.Fatalf("old contents changed: %q, %v", got, err)
	}
	if got, err := os.ReadDir(dir); err != nil || len(got) != 1 {
		t.Fatalf("temporary file left behind: %v, %v", got, err)
	}
	if err := atomicWrite(path, func(w io.Writer) error { _, err := io.WriteString(w, "complete"); return err }); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "complete" {
		t.Fatalf("new contents not committed: %q, %v", got, err)
	}
	directory := filepath.Join(dir, "existing-directory")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(directory, "old.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(directory, func(w io.Writer) error { _, err := io.WriteString(w, "replacement"); return err }); err == nil {
		t.Fatal("rename unexpectedly replaced a nonempty directory")
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "keep" {
		t.Fatalf("rename failure changed original data: %q, %v", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("rename left a temporary file: %v, %v", entries, err)
	}
}
