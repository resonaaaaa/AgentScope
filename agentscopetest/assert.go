package agentscopetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/resonaaaaa/AgentScope/regression"
)

func helperError(result regression.CaseResult, stage string, err error, message string) (regression.CaseResult, error) {
	kind := "execution"
	switch {
	case errors.Is(err, context.Canceled):
		kind = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		kind = "timeout"
	}
	result.Status = regression.Error
	result.Error = &regression.CaseError{Stage: stage, Kind: kind, Message: message}
	return result, err
}

func resultError(result regression.CaseResult) error {
	if result.Error != nil {
		return fmt.Errorf("%s: %s", result.Error.Stage, result.Error.Message)
	}
	return nil
}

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
