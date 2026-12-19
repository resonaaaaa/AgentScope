package diff

import (
	"fmt"
	"maps"
	"slices"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/internal/protection"
	"github.com/resonaaaaa/AgentScope/recording"
)

// Compare aligns two validated traces and reports observed differences using safe summaries.
func Compare(baseline, candidate Input, options Options) (DiffReport, error) {
	for _, side := range []struct {
		name  string
		input Input
	}{{"baseline", baseline}, {"candidate", candidate}} {
		if err := validateInput(side.input); err != nil {
			return DiffReport{}, fmt.Errorf("%s: %w", side.name, err)
		}
	}
	left, right := baseline.Trace, candidate.Trace
	stepBudget := maxAlignmentCells
	pairs, err := align(len(left.Steps), len(right.Steps), &stepBudget, func(i, j int) matchWeight {
		a, b := left.Steps[i], right.Steps[j]
		if a.Kind != b.Kind {
			return noMatch
		}
		if a.Kind == inspect.ToolStep && a.ToolName == b.ToolName {
			return preferredMatch
		}
		return regularMatch
	})
	if err != nil {
		return DiffReport{}, fmt.Errorf("steps: %w", err)
	}
	a, err := prepareTrace(left)
	if err != nil {
		return DiffReport{}, fmt.Errorf("baseline: %w: %w", ErrInvalidTrace, err)
	}
	b, err := prepareTrace(right)
	if err != nil {
		return DiffReport{}, fmt.Errorf("candidate: %w: %w", ErrInvalidTrace, err)
	}
	protect := func(s string) string { return protection.DisplayText(s, options.Credentials...) }
	r := DiffReport{
		Baseline: Source{protect(left.Run.ID), baseline.Format}, Candidate: Source{protect(right.Run.ID), candidate.Format},
		ConditionChanges: []FieldChange{}, StepDiffs: []StepDiff{}, RunResultChanges: []FieldChange{}, RecordingIntegrityChanges: []IntegrityChange{},
		Metrics: Metrics{Baseline: runMetrics(left), Candidate: runMetrics(right), Steps: []StepMetrics{}},
	}
	var history messageHistory
	if err := r.compareConditions(left.Run, right.Run, a, b, &history); err != nil {
		return DiffReport{}, err
	}
	r.compareResult(left.Run, right.Run, a.output, b.output)
	var integrity []FieldChange
	integrity = compareValue(integrity, "run.recording_status", text(string(left.Run.RecordingStatus)), text(string(right.Run.RecordingStatus)))
	integrity = compareErrors(integrity, "run.recording_error.", left.Run.RecordingError, right.Run.RecordingError)
	for _, field := range integrity {
		r.RecordingIntegrityChanges = append(r.RecordingIntegrityChanges, IntegrityChange{Kind: "changed", Field: &field})
	}
	leftLocations := r.recordLocations(left, "baseline", protect)
	rightLocations := r.recordLocations(right, "candidate", protect)
	i, j := 0, 0
	for _, p := range pairs {
		r.addSingleSteps(leftLocations[i:p.left], rightLocations[j:p.right], true, true)
		err := r.compareStep(left.Steps[p.left], right.Steps[p.right], a.steps[p.left], b.steps[p.right],
			leftLocations[p.left], rightLocations[p.right], &history)
		if err != nil {
			return DiffReport{}, err
		}
		i, j = p.left+1, p.right+1
	}
	r.addSingleSteps(leftLocations[i:], rightLocations[j:], complete(right), complete(left))
	return r, nil
}

func compareValue(dst []FieldChange, path string, a, b value) []FieldChange {
	if !a.equal(b) {
		return append(dst, FieldChange{path, a.label(), b.label()})
	}
	return dst
}

func compareFields(dst []FieldChange, prefix string, a, b map[string]value, include func(string) bool) []FieldChange {
	keys := make(map[string]struct{}, len(a)+len(b))
	for path := range a {
		keys[path] = struct{}{}
	}
	for path := range b {
		keys[path] = struct{}{}
	}
	for _, path := range slices.Sorted(maps.Keys(keys)) {
		if include == nil || include(path) {
			dst = compareValue(dst, prefix+path, a[path], b[path])
		}
	}
	return dst
}

func compareErrors(dst []FieldChange, prefix string, a, b *recording.RecordedError) []FieldChange {
	fields := func(e *recording.RecordedError) (kind, code value) {
		if e != nil {
			return text(string(e.Kind)), text(e.Code)
		}
		return
	}
	aKind, aCode := fields(a)
	bKind, bCode := fields(b)
	dst = compareValue(dst, prefix+"kind", aKind, bKind)
	return compareValue(dst, prefix+"code", aCode, bCode)
}

func (r *DiffReport) compareConditions(left, right recording.Run, a, b preparedTrace, history *messageHistory) error {
	changes := r.ConditionChanges
	changes = compareValue(changes, "run.input", text(left.Input), text(right.Input))
	changes = compareValue(changes, "run.agent_type", text(left.AgentType), text(right.AgentType))
	changes = compareValue(changes, "run.agent_version", text(left.AgentVersion), text(right.AgentVersion))
	changes = compareValue(changes, "run.config", a.config, b.config)
	if a.first != nil && b.first != nil {
		changes = compareFields(changes, "model_input.", a.first.settings, b.first.settings, nil)
	}
	var err error
	r.ConditionChanges, err = history.initial(changes, a.first, b.first)
	return err
}

func (r *DiffReport) compareResult(left, right recording.Run, a, b *message) {
	if left.FinishedAt == nil || right.FinishedAt == nil {
		return
	}
	changes := compareValue(r.RunResultChanges, "run.status", text(string(left.Status)), text(string(right.Status)))
	switch {
	case a != nil && b != nil:
		changes = compareFields(changes, "run.output.", a.fields, b.fields, nil)
	case a != nil:
		changes = append(changes, FieldChange{"run.output", "message", "unset"})
	case b != nil:
		changes = append(changes, FieldChange{"run.output", "unset", "message"})
	}
	r.RunResultChanges = compareErrors(changes, "run.error.", left.Error, right.Error)
}

func complete(t inspect.Trace) bool { return t.Run.RecordingStatus == recording.RecordingComplete }

// recordLocations returns a slice of StepLocation for each step in the trace, and records any integrity issues.
func (r *DiffReport) recordLocations(t inspect.Trace, side string, protect func(string) string) []*StepLocation {
	if !complete(t) {
		r.RecordingIntegrityChanges = append(r.RecordingIntegrityChanges, IntegrityChange{Kind: "tail_not_observed", Side: side})
	}
	locations := make([]*StepLocation, len(t.Steps))
	for i, s := range t.Steps {
		location := &StepLocation{
			Kind: s.Kind, Status: s.Status(), CallID: protect(s.CallID), ToolName: protect(s.ToolName), StartedSequence: s.StartedSequence,
			FinishedSequence: copyOf(s.FinishedSequence), StartedAt: s.StartedAt, FinishedAt: copyOf(s.FinishedAt),
		}
		locations[i] = location
		if s.Status() == inspect.StepPending {
			r.RecordingIntegrityChanges = append(r.RecordingIntegrityChanges, IntegrityChange{Kind: "unpaired_call", Side: side, Step: location})
		}
	}
	return locations
}

// addSingleSteps appends a sequence of single-sided steps to the report, classifying them as added or removed if allowed, or as integrity issues otherwise.
func (r *DiffReport) addSingleSteps(left, right []*StepLocation, canRemove, canAdd bool) {
	for _, step := range left {
		if canRemove {
			r.StepDiffs = append(r.StepDiffs, StepDiff{Classification: Removed, Baseline: step})
		} else {
			r.RecordingIntegrityChanges = append(r.RecordingIntegrityChanges, IntegrityChange{Kind: "not_observed", Side: "candidate", Step: step})
		}
	}
	for _, step := range right {
		if canAdd {
			r.StepDiffs = append(r.StepDiffs, StepDiff{Classification: Added, Candidate: step})
		} else {
			r.RecordingIntegrityChanges = append(r.RecordingIntegrityChanges, IntegrityChange{Kind: "not_observed", Side: "baseline", Step: step})
		}
	}
}

// compareStep compares two steps and appends a StepDiff to the report, classifying it as unchanged or modified.
func (r *DiffReport) compareStep(left, right inspect.Step, a, b preparedStep, here, there *StepLocation, history *messageHistory) error {
	result := StepDiff{Classification: Unchanged, Baseline: here, Candidate: there}
	changes := compareValue(nil, "status", text(string(here.Status)), text(string(there.Status)))
	if a.request != nil {
		l, r := a.request, b.request
		changes = compareFields(changes, "model_input.", l.settings, r.settings, func(path string) bool {
			return l.before != nil && !l.settings[path].equal(l.before.settings[path]) ||
				r.before != nil && !r.settings[path].equal(r.before.settings[path])
		})
		var err error
		changes, err = history.compare(changes, l, r)
		if err != nil {
			return err
		}
	} else {
		changes = compareValue(changes, "tool_name", text(left.ToolName), text(right.ToolName))
		changes = compareValue(changes, "tool_input", a.input, b.input)
	}
	if here.Status != inspect.StepPending && there.Status != inspect.StepPending {
		changes = compareFields(changes, "model_output.", a.response, b.response, nil)
		changes = compareValue(changes, "tool_output", a.output, b.output)
		changes = compareErrors(changes, "error.", left.Error, right.Error)
	}
	if len(changes) != 0 {
		result.Classification, result.Changes = Modified, changes
	}
	r.StepDiffs = append(r.StepDiffs, result)
	before := StepObservations{Duration: left.Duration(), Usage: stepUsage(left)}
	after := StepObservations{Duration: right.Duration(), Usage: stepUsage(right)}
	if !equalOptional(before.Duration, after.Duration) || !equalOptional(before.Usage, after.Usage) {
		r.Metrics.Steps = append(r.Metrics.Steps, StepMetrics{here, there, before, after})
	}
	return nil
}

// runMetrics returns the total duration and token usage of a trace.
func runMetrics(t inspect.Trace) RunMetrics {
	summary := t.Summary()
	return RunMetrics{summary.Duration, summary.Tokens}
}

func stepUsage(s inspect.Step) *agentscope.Usage {
	if s.ModelOutput == nil {
		return nil
	}
	return copyOf(s.ModelOutput.Usage)
}

func copyOf[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func equalOptional[T comparable](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
