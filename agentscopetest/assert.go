package agentscopetest

import (
	"encoding/json"
	"testing"

	"github.com/resonaaaaa/AgentScope/regression"
)

// RequirePass reports a regression failure at the user's test call site.
func RequirePass(t testing.TB, result regression.CaseResult, err error) {
	t.Helper()
	if result.Passed() && err == nil {
		return
	}
	data, encodeErr := json.MarshalIndent(result, "", "  ")
	if encodeErr != nil || result.Status == "" {
		t.Fatal("regression did not produce a usable result")
	}
	t.Fatalf("regression case did not pass\n%s", data)
}
