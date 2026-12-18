package agentscopetest

import (
	"github.com/resonaaaaa/AgentScope/regression"
	"testing"
)

// RequireTracePass checks the ordered trace budget results without exposing raw evidence.
func RequireTracePass(t testing.TB, r regression.TraceResults) {
	t.Helper()
	if len(r) == 0 {
		t.Fatal("no trace cases")
	}
	for i, v := range r {
		if v.Status != "passed" {
			t.Fatalf("trace case %d: %s", i+1, v.Status)
		}
	}
}
