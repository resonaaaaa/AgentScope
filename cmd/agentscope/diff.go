package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/resonaaaaa/AgentScope/diff"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type snapshotReader interface {
	Snapshot(context.Context, string) (recording.Snapshot, error)
}

type diffSource struct{ kind, reference string }

func parseDiffSource(kind, reference string) (diffSource, error) {
	switch kind {
	case "run":
		if !validID(reference) {
			return diffSource{}, badArgs("invalid diff run ID")
		}
	case "snapshot":
		if strings.TrimSpace(reference) == "" {
			return diffSource{}, badArgs("diff snapshot path is required")
		}
	default:
		return diffSource{}, badArgs("diff source must be run or snapshot")
	}
	return diffSource{kind, reference}, nil
}

func (s diffSource) load(ctx context.Context, store snapshotReader) (diff.Input, error) {
	var source snapshotfile.LoadedSnapshot
	var err error
	if s.kind == "run" {
		source.Snapshot, err = store.Snapshot(ctx, s.reference)
	} else {
		source, err = loadSnapshotFile(ctx, s.reference)
	}
	if err != nil {
		return diff.Input{}, err
	}
	trace, err := inspect.Build(source.Snapshot)
	return diff.Input{Trace: trace, Format: source.Format}, err
}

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
	left, err := parseDiffSource(positionals[0], positionals[1])
	if err != nil {
		return err
	}
	right, err := parseDiffSource(positionals[2], positionals[3])
	if err != nil {
		return err
	}
	var store snapshotReader
	if left.kind == "run" || right.kind == "run" {
		reader, closeDB, err := connect(ctx)
		if err != nil {
			return err
		}
		defer closeDB()
		store = reader
	}
	a, err := left.load(ctx, store)
	if err != nil {
		return fmt.Errorf("baseline: %w", err)
	}
	b, err := right.load(ctx, store)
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
