package diff

import (
	legacy "github.com/resonaaaaa/AgentScope/diff"
)

// Keep v1 types and methods owned by their original package.
type Classification = legacy.Classification
type Input = legacy.Input
type Options = legacy.Options
type Source = legacy.Source
type StepLocation = legacy.StepLocation
type FieldChange = legacy.FieldChange
type StepDiff = legacy.StepDiff
type IntegrityChange = legacy.IntegrityChange
type RunMetrics = legacy.RunMetrics
type StepObservations = legacy.StepObservations
type StepMetrics = legacy.StepMetrics
type Metrics = legacy.Metrics
type DiffReport = legacy.DiffReport
type Divergence = legacy.Divergence

const (
	Unchanged = legacy.Unchanged
	Modified  = legacy.Modified
	Added     = legacy.Added
	Removed   = legacy.Removed
)

var (
	ErrTooLarge         = legacy.ErrTooLarge
	ErrInvalidTrace     = legacy.ErrInvalidTrace
	ErrDiagnosticExport = legacy.ErrDiagnosticExport
)

func Compare(a, b Input, options Options) (DiffReport, error) { return legacy.Compare(a, b, options) }
