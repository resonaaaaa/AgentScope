package regression

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/analysis/diff"
	"github.com/resonaaaaa/AgentScope/analysis/evaluate"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestCandidateFormatStopsBaselineLoad(t *testing.T) {
	candidate := load(t, "diff-baseline")
	candidate.Format = snapshotfile.DiagnosticExport
	result := EvaluateCase(t.Context(), "case", candidate, nil, func(context.Context) (Resolution, error) {
		t.Fatal("baseline loaded before rejecting diagnostic evidence")
		return Resolution{}, nil
	})
	if result.Status != Error || result.Error == nil || result.Error.Stage != "candidate" ||
		result.Error.Kind != "source_format" || result.Evaluation != nil || result.Diff != nil {
		t.Fatal(result)
	}
}

func TestBaselineErrorsPreserveCandidateEvidence(t *testing.T) {
	rules, err := evaluate.ParseConfig([]byte(ruleConfig))
	if err != nil {
		t.Fatal(err)
	}
	candidate := load(t, "diff-candidate")
	want := EvaluateCase(t.Context(), "case", candidate, &rules, nil)
	if want.Status != Failed || want.Evaluation == nil {
		t.Fatal("fixture must fail a rule before baseline resolution")
	}
	for _, tc := range []struct {
		kind  string
		cause error
	}{
		{"canceled", context.Canceled},
		{"timeout", context.DeadlineExceeded},
		{"run_not_found", agentscope.ErrRunNotFound},
		{"invalid_file", snapshotfile.ErrInvalidFile},
		{"invalid_file", snapshotfile.ErrFileTooLarge},
		{"invalid_trace", agentscope.ErrReplayIntegrity},
		{"invalid_trace", diff.ErrInvalidTrace},
		{"diff_limit", diff.ErrTooLarge},
		{"read", errors.New("unavailable")},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			got := EvaluateCase(t.Context(), "case", candidate, &rules, func(context.Context) (Resolution, error) {
				return Resolution{}, fmt.Errorf("private detail: %w", tc.cause)
			})
			if got.Status != Error || got.Error == nil || got.Error.Stage != "baseline" ||
				got.Error.Kind != tc.kind || strings.Contains(got.Error.Message, "private detail") {
				t.Fatalf("wrong or unsafe classification: %+v", got.Error)
			}
			if got.Diff != nil || !reflect.DeepEqual(got.Evaluation, want.Evaluation) {
				t.Fatal("baseline failure changed the candidate evidence")
			}
		})
	}
}
