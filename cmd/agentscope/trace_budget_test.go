package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestMixedTraceSuite(t *testing.T) {
	t.Chdir("../../testdata")
	t.Setenv(dsnKey, "invalid")
	for _, tc := range []struct {
		cmd  string
		code int
		want string
	}{
		{"test --trace-suite regression/trace-suite.json", 1, "case 1: passed\ncase 2: failed\ncase 3: insufficient_evidence\n"},
		{"eval sdk-snapshot snapshots/v2-sync.json --rules evaluate/sdk-budget.json", 0, "passed models=1 tools=2"},
		{"diff sdk-snapshot snapshots/v2-sync.json sdk-snapshot snapshots/v2-sync.json --json", 0, "stable"},
		{"test --trace-suite regression/suite.json", 2, ""},
		{"test --trace-suite regression/no.json", 3, ""},
	} {
		var out, stderr bytes.Buffer
		if code := run(t.Context(), strings.Fields(tc.cmd), &out, &stderr); code != tc.code || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%s: %d %s %s", tc.cmd, code, out.String(), stderr.String())
		}
	}
}
