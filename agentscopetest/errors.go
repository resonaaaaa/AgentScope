package agentscopetest

import (
	"context"
	"errors"
	"fmt"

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
