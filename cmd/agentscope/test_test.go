// Tests offline Suite reports, configuration errors, failed sources, short writes and status precedence.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

const suiteSample = "../../testdata/regression/suite.json"

func snapshotSource(path string) string {
	return fmt.Sprintf(`{"kind":"snapshot","path":%q}`, filepath.ToSlash(path))
}
func runSource(id string) string { return fmt.Sprintf(`{"kind":"run","run_id":%q}`, id) }

func suiteWithCases(t *testing.T, rules, cases string) string {
	t.Helper()
	return writeEvalFile(t, fmt.Sprintf(`{"schema_version":"1.0.0","rule_sets":[{"id":"r","config":%s}],"cases":[%s]}`, rules, cases))
}

const lookupRules = `{"schema_version":"1.0.0","rules":[{"id":"args","type":"tool.arguments","tool":"lookup","path":"/id","expected":1}]}`
const statusRules = `{"schema_version":"1.0.0","rules":[{"id":"status","type":"run.status","expected":"succeeded"}]}`

func absolute(t *testing.T, path string) string {
	t.Helper()
	p, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func suiteCaseJSON(id, candidate, baseline string) string {
	text := fmt.Sprintf(`{"id":%q,"rule_set":"r","candidate":%s`, id, candidate)
	if baseline != "" {
		text += `,"baseline":` + baseline
	}
	return text + "}"
}

func runSuiteReport(t *testing.T, ctx context.Context, path string, code int) regression.SuiteResult {
	t.Helper()
	var out, stderr bytes.Buffer
	if got := run(ctx, []string{"test", "--suite", path, "--json"}, &out, &stderr); got != code || stderr.Len() != 0 {
		t.Fatalf("exit=%d, want %d, stderr=%q", got, code, stderr.String())
	}
	var report regression.SuiteResult
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestSuiteCLI(t *testing.T) {
	t.Setenv(dsnKey, "")
	t.Setenv("DEEPSEEK_API_KEY", "sk-case-credential")
	report := runSuiteReport(t, t.Context(), suiteSample, 1)
	if report.Counts() != (regression.Counts{Total: 2, Passed: 1, Failed: 1}) || report.Cases[1].Diff.FirstDivergence == nil ||
		report.Cases[1].Evaluation.Results[0].Issues[0].Location.StartedSequence != 4 {
		t.Fatal(report)
	}
	base := snapshotSource(absolute(t, evalBaseline))
	candidate := snapshotSource(absolute(t, "../../testdata/diff/diff-candidate.json"))
	passing := suiteWithCases(t, lookupRules, suiteCaseJSON("base", base, ""))
	runSuiteReport(t, t.Context(), passing, 0)
	loaded, err := loadSnapshotFile(t.Context(), evalBaseline)
	if err != nil {
		t.Fatal(err)
	}
	var diag bytes.Buffer
	if err := snapshotfile.WriteDiagnosticExport(&diag, loaded.Snapshot, snapshotfile.DiagnosticOptions{}); err != nil {
		t.Fatal(err)
	}
	damaged, err := os.ReadFile(evalBaseline)
	if err != nil {
		t.Fatal(err)
	}
	mixed := suiteWithCases(t, lookupRules, strings.Join([]string{
		suiteCaseJSON("sk-case-credential", candidate, ""),
		suiteCaseJSON("diagnostic", base, snapshotSource(writeEvalFile(t, diag.String()))),
		suiteCaseJSON("damaged", snapshotSource(writeEvalFile(t, strings.Replace(string(damaged), "Stock checked.", "Stock changed.", 1))), ""),
		suiteCaseJSON("last", base, ""),
	}, ","))
	report = runSuiteReport(t, t.Context(), mixed, 3)
	if report.Counts() != (regression.Counts{Total: 4, Passed: 1, Failed: 1, Errors: 2}) || report.Cases[0].ID != "[REDACTED]" ||
		report.Cases[1].Error.Kind != "source_format" || !report.Cases[1].Evaluation.Passed() || report.Cases[2].Error.Kind != "invalid_file" || report.Cases[3].ID != "last" {
		t.Fatal(report)
	}
	var out, stderr bytes.Buffer
	if code := run(t.Context(), []string{"test", "--suite", mixed}, &out, &stderr); code != 3 || stderr.Len() != 0 {
		t.Fatal(code, stderr.String())
	}
	for _, s := range []string{"[FAILED]", "[ERROR]", "[PASSED]", "Step 2, Sequence 4", "assertion_failed"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("missing %q", s)
		}
	}
	for _, s := range []string{"sk-case-credential", "Stock checked.", "input.json"} {
		if strings.Contains(out.String(), s) {
			t.Fatal("sensitive report")
		}
	}
}

func TestSuiteCLIConfigurationAndIO(t *testing.T) {
	t.Setenv(dsnKey, "")
	missingDSN := suiteWithCases(t, statusRules, suiteCaseJSON("db", runSource("test"), ""))
	invalid := suiteWithCases(t, statusRules, suiteCaseJSON("bad", runSource("test"), "null"))
	for _, tc := range []struct {
		args     []string
		code     int
		expected string
	}{
		{nil, 2, "--suite"},
		{[]string{"--suite", invalid}, 2, "cases[0].baseline"},
		{[]string{"--suite", missingDSN}, 2, dsnKey},
		{[]string{"--suite", "path-that-does-not-exist.json"}, 3, "could not read the suite"},
	} {
		var out, stderr bytes.Buffer
		if code := run(t.Context(), append([]string{"test"}, tc.args...), &out, &stderr); code != tc.code || out.Len() != 0 || !strings.Contains(stderr.String(), tc.expected) {
			t.Fatal(tc, code, stderr.String())
		}
	}
	args := []string{"test", "--suite", suiteSample}
	for _, flags := range [][]string{nil, {"--json"}} {
		for _, short := range []bool{false, true} {
			if got := run(t.Context(), append(args, flags...), brokenEvalWriter{short}, io.Discard); got != 3 {
				t.Fatal("write failure", got)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	report := runSuiteReport(t, ctx, suiteSample, 3)
	if report.Counts().Errors != 2 || report.Cases[1].Error.Kind != "canceled" {
		t.Fatal(report)
	}
}

func TestSuiteCLIUnavailableDatabase(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv(dsnKey, "test:private@tcp("+address+")/regression")
	cases := suiteCaseJSON("db", runSource("test"), "") + "," + suiteCaseJSON("file", snapshotSource(absolute(t, evalBaseline)), "")
	report := runSuiteReport(t, t.Context(), suiteWithCases(t, statusRules, cases), 3)
	if report.Counts() != (regression.Counts{Total: 2, Passed: 1, Errors: 1}) || report.Cases[0].Error.Kind != "read" {
		t.Fatal(report)
	}
}
