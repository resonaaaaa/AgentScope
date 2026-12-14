package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func validID(id string) bool { return id != "" && strings.TrimSpace(id) == id && len(id) <= 255 }

func loadSnapshotFile(ctx context.Context, path string) (snapshotfile.LoadedSnapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return snapshotfile.LoadedSnapshot{}, err
	}
	defer file.Close()
	return (snapshotfile.Loader{}).Load(ctx, file)
}

func runInspect(ctx context.Context, args []string, out io.Writer) error {
	fs := flagSet("inspect")
	asJSON := fs.Bool("json", false, "output JSON")
	var diagnostic diagnosticFlags
	diagnostic.register(fs)
	positionals, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(positionals) != 2 {
		return badArgs("inspect requires run ID or snapshot PATH")
	}
	options, err := diagnostic.options()
	if err != nil {
		return err
	}
	var source snapshotfile.LoadedSnapshot
	switch positionals[0] {
	case "snapshot":
		source, err = loadSnapshotFile(ctx, positionals[1])
		if err != nil {
			return err
		}
	case "run":
		if !validID(positionals[1]) {
			return badArgs("invalid run ID")
		}
		store, closeDB, err := connect(ctx)
		if err != nil {
			return err
		}
		defer closeDB()
		source.Snapshot, err = store.Snapshot(ctx, positionals[1])
		if err != nil {
			return err
		}
	default:
		return badArgs("inspect source must be run or snapshot")
	}
	report, err := inspect.NewReport(source, options)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(out).Encode(report)
	}
	return printReport(out, report)
}

func printReport(out io.Writer, report inspect.Report) error {
	run, summary := report.Run, report.Summary
	elapsed := "unavailable"
	if summary.Duration != nil {
		elapsed = summary.Duration.String()
	}
	if _, err := fmt.Fprintf(out, "Run %q (%q %q) %s/%s | duration %s\n",
		run.ID, run.AgentType, run.AgentVersion, run.Status, run.RecordingStatus, elapsed); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "Model calls %d | tool calls %d | completed %d | unfinished %d | failed %d\n",
		summary.ModelCalls, summary.ToolCalls, summary.CompletedSteps, summary.PendingSteps, summary.FailedSteps); err != nil {
		return err
	}
	tokens := summary.Tokens
	if _, err := fmt.Fprintf(out, "Tokens %s | reported %d | missing %d | reported prompt/completion/total %d/%d/%d\n",
		tokens.Status, tokens.ReportedCalls, tokens.MissingCalls, tokens.PromptTokens, tokens.CompletionTokens, tokens.TotalTokens); err != nil {
		return err
	}
	if report.SourceFormat != "" {
		if _, err := fmt.Fprintln(out, "Source:", report.SourceFormat); err != nil {
			return err
		}
	}
	if err := writeDetail(out, "Run details", run); err != nil {
		return err
	}
	for _, step := range report.Steps {
		end := "-"
		if step.FinishedSequence != nil {
			end = fmt.Sprint(*step.FinishedSequence)
		}
		elapsed := "unavailable"
		if step.Duration != nil {
			elapsed = step.Duration.String()
		}
		if _, err := fmt.Fprintf(out, "Step %d..%s %s %s tool=%q duration=%s\n",
			step.StartedSequence, end, step.Kind, step.Status, step.ToolName, elapsed); err != nil {
			return err
		}
		if err := writeDetail(out, "  Detail", step); err != nil {
			return err
		}
	}
	if report.SourceDiagnostic != nil {
		if err := writeDetail(out, "Source protection", report.SourceDiagnostic); err != nil {
			return err
		}
	}
	return writeDetail(out, "Display protection", report.Presentation)
}
func writeDetail(out io.Writer, label string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s: %s\n", label, data)
	return err
}
