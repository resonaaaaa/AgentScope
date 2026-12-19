package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/resonaaaaa/AgentScope/diff"
)

func runDiff(ctx context.Context, args []string, out io.Writer) error {
	fs := flagSet("diff")
	asJSON := fs.Bool("json", false, "output the full JSON report")
	showUnchanged := fs.Bool("show-unchanged", false, "include unchanged steps in text")
	positionals, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(positionals) != 4 {
		return badArgs("diff requires two sources: (run ID | snapshot PATH) (run ID | snapshot PATH)")
	}
	if sdkKind(positionals[0]) || sdkKind(positionals[2]) {
		return diffSDK(ctx, positionals, out, *asJSON, *showUnchanged)
	}
	left, err := parseSource("diff", positionals[0], positionals[1])
	if err != nil {
		return err
	}
	right, err := parseSource("diff", positionals[2], positionals[3])
	if err != nil {
		return err
	}
	var inputs resolver
	defer inputs.close()
	if err := inputs.open(ctx, left.kind == "run" || right.kind == "run"); err != nil {
		return err
	}
	a, err := inputs.diffInput(ctx, left)
	if err != nil {
		return fmt.Errorf("baseline: %w", err)
	}
	b, err := inputs.diffInput(ctx, right)
	if err != nil {
		return fmt.Errorf("candidate: %w", err)
	}
	report, err := diff.Compare(a, b, diff.Options{Credentials: credentials()})
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(struct {
			diff.DiffReport
			FirstDivergence *diff.Divergence `json:"first_divergence"`
			ChangeCount     int              `json:"change_count"`
		}{report, report.FirstDivergence(), report.ChangeCount()})
	}
	return printDiff(out, report, *showUnchanged)
}

func printDiff(out io.Writer, r diff.DiffReport, showUnchanged bool) error {
	if _, err := fmt.Fprintf(out, "Baseline %q | candidate %q | changes %d\n", r.Baseline.RunID, r.Candidate.RunID, r.ChangeCount()); err != nil {
		return err
	}
	if err := writeDetail(out, "Condition Changes", r.ConditionChanges); err != nil {
		return err
	}
	first := r.FirstDivergence()
	for i, step := range r.StepDiffs {
		if step.Classification == diff.Unchanged && !showUnchanged {
			continue
		}
		label := fmt.Sprintf("Step %d %s", i+1, step.Classification)
		if step.Classification != diff.Unchanged && first != nil && first.StepIndex != nil {
			if *first.StepIndex == i {
				label += " (First Divergence)"
			} else {
				label += " (Subsequent Difference)"
			}
		}
		if err := writeDetail(out, label, step); err != nil {
			return err
		}
	}
	resultLabel := "Run Result Changes"
	if len(r.RunResultChanges) != 0 {
		if first.RunResult {
			resultLabel += " (First Divergence)"
		} else {
			resultLabel += " (Subsequent Difference)"
		}
	}
	if err := writeDetail(out, resultLabel, r.RunResultChanges); err != nil {
		return err
	}
	if err := writeDetail(out, "Recording Integrity Changes", r.RecordingIntegrityChanges); err != nil {
		return err
	}
	if err := writeDetail(out, "Metrics", r.Metrics); err != nil {
		return err
	}
	if first == nil {
		_, err := fmt.Fprintln(out, "First Divergence: none")
		return err
	}
	return nil
}
