package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestSDKInspectIsExplicitAndProtected(t *testing.T) {
	t.Chdir("../../testdata/snapshots")
	t.Setenv("DEEPSEEK_API_KEY", "text-value")
	t.Setenv(dsnKey, "invalid")
	for _, name := range []string{"failed", "partial"} {
		var out, stderr bytes.Buffer
		code := run(t.Context(), []string{"inspect", "sdk-snapshot", "v2-" + name + ".json", "--json"}, &out, &stderr)
		if code != 0 || !strings.Contains(out.String(), "[REDACTED]") || strings.Contains(out.String(), "text-value") || strings.Contains(out.String(), "tool-value") {
			t.Fatal(code, stderr.String(), out.String())
		}
	}
}
