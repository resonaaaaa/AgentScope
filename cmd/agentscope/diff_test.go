// Tests offline Diff routing, display modes, credential masking, and exit codes.
package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/diff"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestDiffOffline(t *testing.T) {
	t.Setenv(dsnKey, "")
	t.Setenv("DEEPSEEK_API_KEY", "lookup")
	baseline := filepath.FromSlash("../../testdata/diff/diff-baseline.json")
	candidate := filepath.FromSlash("../../testdata/diff/diff-candidate.json")
	args := []string{"diff", "snapshot", baseline, "snapshot", candidate}
	runCLI := func(args []string, wantCode int) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if status := run(t.Context(), args, &out, &stderr); status != wantCode {
			t.Fatalf("CLI status = %d, want %d: %s", status, wantCode, stderr.String())
		}
		if wantCode != 0 {
			if out.Len() != 0 {
				t.Fatal("failed diff wrote a partial report")
			}
			return stderr.String()
		}
		for _, private := range []string{"lookup", "Check stock.", "Stock checked.", "Stock available."} {
			if strings.Contains(out.String(), private) {
				t.Fatal("report retained a credential or business value")
			}
		}
		return out.String()
	}
	plain := runCLI(args, 0)
	if strings.Contains(plain, "Step 1 unchanged") || !strings.Contains(plain, "First Divergence") ||
		!strings.Contains(plain, "Subsequent Difference") || !strings.Contains(plain, "not_observed") {
		t.Fatalf("unexpected text: %s", plain)
	}
	all := runCLI(append(args, "--show-unchanged"), 0)
	if !strings.Contains(all, "Step 1 unchanged") {
		t.Fatal("text omitted unchanged step explicitly requested")
	}
	output := runCLI(append(args, "--json"), 0)
	var report struct {
		diff.DiffReport
		Divergence *diff.Divergence `json:"first_divergence"`
	}
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.StepDiffs) != 3 || report.StepDiffs[0].Classification != diff.Unchanged ||
		report.Divergence == nil || report.Divergence.StepIndex == nil || *report.Divergence.StepIndex != 1 {
		t.Fatalf("unexpected JSON report: %+v", report)
	}

	source, err := loadSnapshotFile(t.Context(), baseline)
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := snapshotfile.WriteDiagnosticExport(&data, source.Snapshot, snapshotfile.DiagnosticOptions{}); err != nil {
		t.Fatal(err)
	}
	diagnostic := filepath.Join(t.TempDir(), "diagnostic.json")
	if err := os.WriteFile(diagnostic, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if got := runCLI([]string{"diff", "snapshot", baseline, "snapshot", diagnostic}, 3); !strings.Contains(got, "use a Replay Snapshot") {
		t.Fatalf("unexpected diagnostic rejection: %s", got)
	}
	if err := os.WriteFile(diagnostic, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	runCLI([]string{"diff", "snapshot", baseline, "snapshot", diagnostic}, 3)
	runCLI([]string{"diff", "run", "valid", "unknown", "reference"}, 2)
	runCLI([]string{"diff", "run", "valid", "snapshot", baseline}, 2)
}
