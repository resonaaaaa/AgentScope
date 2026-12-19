package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

// Pin the complete CLI contract, including error output, without platform-specific file errors.
func TestOfflineCLIContract(t *testing.T) {
	t.Chdir("../../testdata")
	for _, key := range []string{"DEEPSEEK_API_KEY", dsnKey, "AGENTSCOPE_MYSQL_TEST_DSN", "MYSQL_PASSWORD", "MYSQL_ROOT_PASSWORD", "DATABASE_URL"} {
		t.Setenv(key, "")
	}
	for _, tc := range []struct {
		cmd  string
		code int
		hash string
	}{
		{"inspect snapshot snapshots/snapshot-v1.json", 0, "5e6481c67e74b0af114e731b728e196dd8d637c8ba7536ee3c77d7b11a11ac58"},
		{"inspect snapshot snapshots/v1-diagnostic.json --json", 0, "f2b0c11ebd2403077d04a02d7d99b8b5da5b5302c4981bf1cb3ebf4470f526d3"},
		{"diff snapshot diff/diff-baseline.json snapshot diff/diff-candidate.json --json", 0, "cb6d4ec81abdc1b184d2995835f8b4c348956f0dae50cd3ca4c54198ad3c3e41"},
		{"eval snapshot diff/diff-baseline.json --rules evaluate/eval-rules-pass.json", 0, "3101418315bc5f4e78438487ab0a86392e73dfc7b775feaf620248478642a38b"},
		{"eval snapshot diff/diff-baseline.json --rules evaluate/eval-rules-fail.json --json", 1, "3ebda630cb4e9f232530576d7d2b6b70b9c37a298cc3fb3e5439824c3864d276"},
		{"test --suite regression/suite.json --json", 1, "b1bbbc841a47b9aace90123e589a77f113e7c8d714f1c5e293858e370a549aa5"},
		{"inspect snapshot", 2, "5695c9fecadcdab94a153edea7ef2de2ab9400e318aa16a32f392dc310d497dd"},
		{"eval snapshot snapshots/v1-diagnostic.json --rules evaluate/eval-rules-pass.json", 3, "4f8efbe26990026893cce77a760f195e803ab5e41d9d37bd075f7af408a41ffb"},
		{"inspect snapshot snapshots/v2-sync.json", 3, "fb36f87a069b7b5f0ff1c5c19edacbce516123cf3a78f65109b83ab10a0582b1"},
		{"diff snapshot snapshots/v1-diagnostic.json snapshot snapshots/snapshot-v1.json", 3, "69d6be5ac92babc453e9ec1177bd96d467bfc6cb1c9db086fd1673c0773be181"},
	} {
		var out, stderr bytes.Buffer
		code := run(t.Context(), strings.Fields(tc.cmd), &out, &stderr)
		got := fmt.Sprintf("%x", sha256.Sum256([]byte(out.String()+"\x00"+stderr.String())))
		if got != tc.hash || code != tc.code {
			t.Errorf("%s: code %d hash %s", tc.cmd, code, got)
		}
	}
}
