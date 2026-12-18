package inspect

import (
	"time"

	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type StepReport struct {
	Step
	Status   StepStatus     `json:"status"`
	Duration *time.Duration `json:"duration_ns,omitempty"`
}

type Report struct {
	Run              recording.Run                    `json:"run"`
	Steps            []StepReport                     `json:"steps"`
	Summary          TraceSummary                     `json:"summary"`
	SourceFormat     snapshotfile.Format              `json:"source_format,omitempty"`
	SourceDiagnostic *snapshotfile.DiagnosticMetadata `json:"source_diagnostic,omitempty"`
	Presentation     *snapshotfile.DiagnosticMetadata `json:"presentation"`
}

// NewReport aggregates a protected copy and retains diagnostic provenance.
func NewReport(source snapshotfile.LoadedSnapshot, options snapshotfile.DiagnosticOptions) (Report, error) {
	protected, err := snapshotfile.Redact(source.Snapshot, options)
	if err != nil {
		return Report{}, err
	}
	trace, err := Build(protected.Snapshot)
	if err != nil {
		return Report{}, err
	}
	report := Report{Run: trace.Run, Steps: make([]StepReport, 0, len(trace.Steps)), Summary: trace.Summary(),
		SourceFormat: source.Format, SourceDiagnostic: source.Diagnostic, Presentation: protected.Diagnostic}
	for _, step := range trace.Steps {
		report.Steps = append(report.Steps, StepReport{Step: step, Status: step.Status(), Duration: step.Duration()})
	}
	return report, nil
}
