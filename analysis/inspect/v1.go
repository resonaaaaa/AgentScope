package inspect

import (
	legacy "github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

// Keep v1 types and methods owned by their original package.
type StepKind = legacy.StepKind
type StepStatus = legacy.StepStatus
type Step = legacy.Step
type Trace = legacy.Trace
type TokenUsageStatus = legacy.TokenUsageStatus
type TokenUsageSummary = legacy.TokenUsageSummary
type TraceSummary = legacy.TraceSummary
type StepReport = legacy.StepReport
type Report = legacy.Report

const (
	ModelStep             = legacy.ModelStep
	ToolStep              = legacy.ToolStep
	StepPending           = legacy.StepPending
	StepSucceeded         = legacy.StepSucceeded
	StepFailed            = legacy.StepFailed
	TokenUsageComplete    = legacy.TokenUsageComplete
	TokenUsagePartial     = legacy.TokenUsagePartial
	TokenUsageUnavailable = legacy.TokenUsageUnavailable
)

func Build(s recording.Snapshot) (Trace, error) { return legacy.Build(s) }

func NewReport(s snapshotfile.LoadedSnapshot, options snapshotfile.DiagnosticOptions) (Report, error) {
	return legacy.NewReport(s, options)
}
