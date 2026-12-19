// Tests offline evaluation, text and JSON reports, exit codes, source checks, redaction and write failures.
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

const (
	evalBaseline = "../../testdata/diff/diff-baseline.json"
	evalPass     = "../../testdata/evaluate/eval-rules-pass.json"
	evalFail     = "../../testdata/evaluate/eval-rules-fail.json"
)

func writeEvalFile(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEvalOffline(t *testing.T) {
	t.Setenv(dsnKey, "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	for _, tc := range []struct {
		rules string
		code  int
	}{{evalPass, 0}, {evalFail, 1}} {
		args := []string{"eval", "snapshot", evalBaseline, "--rules", tc.rules}
		for _, asJSON := range []bool{false, true} {
			if asJSON {
				args = append(args, "--json")
			}
			var out, stderr bytes.Buffer
			if code := run(t.Context(), args, &out, &stderr); code != tc.code || stderr.Len() != 0 {
				t.Fatalf("exit=%d, stderr=%s", code, stderr.String())
			}
			if !asJSON {
				if strings.Count(out.String(), "[PASS]") != 6 || strings.Count(out.String(), "[FAIL]") != tc.code {
					t.Fatal(out.String())
				}
				if tc.code == 1 {
					for _, value := range []string{"insufficient_evidence", "Limit 100", "Coverage partial", "Missing 1", "Step 4, Sequence 8"} {
						if !strings.Contains(out.String(), value) {
							t.Errorf("missing %s in %s", value, out.String())
						}
					}
				}
				continue
			}
			var report struct {
				evaluate.EvalResult
				Passed      bool `json:"passed"`
				Count       int  `json:"rule_count"`
				PassedCount int  `json:"passed_count"`
				FailedCount int  `json:"failed_count"`
				IssueCount  int  `json:"issue_count"`
			}
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if report.Passed != (tc.code == 0) || report.PassedCount != 6 || report.FailedCount != tc.code || report.IssueCount != tc.code || report.Count != 6+tc.code || len(report.Results) != report.Count || strings.Count(out.String(), `"passed":true`) != 7-tc.code {
				t.Fatal(out.String())
			}
			if tc.code == 1 {
				rule := report.Results[6]
				if rule.ID != "token-budget" || len(rule.Issues) != 1 || rule.Issues[0].Location.StartedSequence != 8 || rule.Observation.Tokens.MissingCalls != 1 {
					t.Fatal(out.String())
				}
			}
		}
	}
}

func TestEvalErrors(t *testing.T) {
	t.Setenv(dsnKey, "")
	t.Setenv("DEEPSEEK_API_KEY", "private-fixture")
	invalid := writeEvalFile(t, `{"schema_version":"1.0.0","rules":[{"id":"private-fixture","type":"output.regex","expected":"[private-fixture"}]}`)
	loaded, err := loadSnapshotFile(t.Context(), evalBaseline)
	if err != nil {
		t.Fatal(err)
	}
	var diagnostic bytes.Buffer
	if err := snapshotfile.WriteDiagnosticExport(&diagnostic, loaded.Snapshot, snapshotfile.DiagnosticOptions{}); err != nil {
		t.Fatal(err)
	}
	diag := writeEvalFile(t, diagnostic.String())
	data, err := os.ReadFile(evalBaseline)
	if err != nil {
		t.Fatal(err)
	}
	damaged := writeEvalFile(t, strings.ReplaceAll(string(data), "Stock checked.", "Stock changed."))
	oversized := writeEvalFile(t, "")
	if err := os.Truncate(oversized, snapshotfile.MaxFileBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args    []string
		code    int
		message string
	}{
		{[]string{"snapshot", evalBaseline}, 2, "--rules"},
		{[]string{"snapshot", evalBaseline, "--rules", evalPass, "--bogus"}, 2, "option"},
		{[]string{"other", "value", "--rules", evalPass}, 2, "eval requires"},
		{[]string{"run", " bad", "--rules", evalPass}, 2, "eval requires"},
		{[]string{"run", "test", "--rules", invalid}, 2, "rules[0].expected"},
		{[]string{"snapshot", evalBaseline, "--rules", oversized}, 2, "16 MiB"},
		{[]string{"snapshot", evalBaseline, "--rules", "missing-private-fixture.json"}, 3, "agentscope:"},
		{[]string{"snapshot", "missing.json", "--rules", evalPass}, 3, "agentscope:"},
		{[]string{"snapshot", damaged, "--rules", evalPass}, 3, "digest"},
		{[]string{"snapshot", diag, "--rules", evalPass}, 3, "Diagnostic Export"},
	} {
		var out, stderr bytes.Buffer
		code := run(t.Context(), append([]string{"eval"}, tc.args...), &out, &stderr)
		if code != tc.code || out.Len() != 0 || !strings.Contains(stderr.String(), tc.message) || strings.Contains(stderr.String(), "private-fixture") {
			t.Errorf("%v exit=%d, stderr=%s", tc.args, code, stderr.String())
		}
	}
}

func TestEvalReportProtection(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "lookup")
	t.Setenv(dsnKey, "user:secret-fixture@tcp(localhost:3306)/db")
	rules := writeEvalFile(t, `{"schema_version":"1.0.0","rules":[{"id":"secret-fixture","type":"tool.required","tool":"lookup"},{"id":"sk-private-id","type":"output.regex","expected":"private-business-value"},{"id":"arg","type":"tool.arguments","tool":"lookup","path":"/secret-fixture","expected":"private-field"}]}`)
	args := []string{"eval", "snapshot", evalBaseline, "--rules", rules}
	for _, flags := range [][]string{nil, {"--json"}} {
		var out, stderr bytes.Buffer
		if code := run(t.Context(), append(args, flags...), &out, &stderr); code != 1 || stderr.Len() != 0 {
			t.Fatal(code, stderr.String())
		}
		for _, value := range []string{"lookup", "secret-fixture", "sk-private-id", "private-business-value", "private-field", "Stock checked.", "Check stock."} {
			if strings.Contains(out.String(), value) {
				t.Fatal("sensitive value in report")
			}
		}
		if !strings.Contains(out.String(), "[REDACTED]") {
			t.Fatal("missing protected label")
		}
	}
}

type brokenEvalWriter struct{ short bool }

func (w brokenEvalWriter) Write(p []byte) (int, error) {
	if w.short {
		return len(p) - 1, nil
	}
	return 0, io.ErrClosedPipe
}

func TestEvalOutputFailure(t *testing.T) {
	large := writeEvalFile(t, `{"schema_version":"1.0.0","rules":[{"id":"`+strings.Repeat("x", 4096)+`","type":"run.status","expected":"succeeded"}]}`)
	for _, rules := range []string{evalPass, evalFail, large} {
		for _, flags := range [][]string{nil, {"--json"}} {
			for _, short := range []bool{false, true} {
				var stderr bytes.Buffer
				args := append([]string{"eval", "snapshot", evalBaseline, "--rules", rules}, flags...)
				if code := run(t.Context(), args, brokenEvalWriter{short}, &stderr); code != 3 || stderr.Len() == 0 {
					t.Fatalf("write error: %d %s", code, stderr.String())
				}
			}
		}
	}
}
