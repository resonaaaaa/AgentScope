package integration

import (
	"errors"
	"testing"

	d "github.com/resonaaaaa/AgentScope/analysis/diff"
	e "github.com/resonaaaaa/AgentScope/analysis/evaluate"
	i "github.com/resonaaaaa/AgentScope/analysis/inspect"
	"github.com/resonaaaaa/AgentScope/diff"
	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestAnalysisImportCompatibility(t *testing.T) {
	var old inspect.Trace
	var current i.Trace = old
	var back inspect.Trace = current
	if _, err := d.Compare(diff.Input{Trace: back, Format: snapshotfile.DiagnosticExport}, d.Input{}, diff.Options{}); !errors.Is(err, diff.ErrDiagnosticExport) {
		t.Fatal(err)
	}
	if _, err := e.Compile([]evaluate.Rule{}); !errors.Is(err, evaluate.ErrInvalidRules) {
		t.Fatal(err)
	}
	if _, err := evaluate.Compile([]e.Rule{}); !errors.Is(err, e.ErrInvalidRules) {
		t.Fatal(err)
	}
	oversized := d.Input{Trace: i.Trace{Steps: make([]inspect.Step, 4001)}}
	if _, err := diff.Compare(oversized, d.Input{}, d.Options{}); !errors.Is(err, d.ErrTooLarge) {
		t.Fatal(err)
	}
}
