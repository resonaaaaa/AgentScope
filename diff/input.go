package diff

import (
	"errors"
	"fmt"

	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

var (
	ErrInvalidTrace     = errors.New("invalid diff trace")
	ErrDiagnosticExport = errors.New("Diagnostic Export cannot be compared precisely; use a Replay Snapshot")
)

func validateInput(input Input) error {
	switch input.Format {
	case "", snapshotfile.ReplaySnapshot:
	case snapshotfile.DiagnosticExport:
		return ErrDiagnosticExport
	default:
		return fmt.Errorf("%w: unsupported source format", ErrInvalidTrace)
	}
	if len(input.Trace.Steps) > maxSteps {
		return ErrTooLarge
	}
	if err := input.Trace.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidTrace, err)
	}
	return nil
}
