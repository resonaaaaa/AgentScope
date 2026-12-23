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
)

func TestOfflineCLIContract(t *testing.T) {
	base := "../../testdata/"
	for _, tc := range []struct {
		code int
		cmd  string
	}{
		{0, "inspect snapshot snapshots/sync.json --json"},
		{0, "inspect snapshot snapshots/diagnostic.json"},
		{3, "eval snapshot snapshots/diagnostic.json --rules evaluate/sdk-budget.json"},
		{2, "inspect sdk-snapshot snapshots/sync.json"},
		{0, "eval snapshot diff/diff-baseline.json --rules evaluate/eval-rules-pass.json"},
		{1, "eval snapshot diff/diff-baseline.json --rules evaluate/eval-rules-fail.json"},
		{1, "test --suite regression/suite.json"},
		{0, "diff snapshot diff/diff-baseline.json snapshot diff/diff-candidate.json"},
	} {
		args := strings.Fields(tc.cmd)
		for i, v := range args {
			if strings.HasSuffix(v, ".json") {
				args[i] = base + v
			}
		}
		var b bytes.Buffer
		if got := run(t.Context(), args, &b, &b); got != tc.code || strings.Contains(b.String(), "local answer") {
			t.Errorf("%v: %d %s", args, got, b.String())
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
