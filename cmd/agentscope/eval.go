package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func runEval(ctx context.Context, args []string, out io.Writer) (bool, error) {
	fs := flagSet("eval")
	path := fs.String("rules", "", "JSON rule configuration")
	asJSON := fs.Bool("json", false, "output JSON")
	source, err := parseFlags(fs, args)
	if err != nil {
		return false, err
	}
	if len(source) != 2 || strings.TrimSpace(*path) == "" || strings.TrimSpace(source[1]) == "" ||
		(source[0] != "run" && source[0] != "snapshot") || (source[0] == "run" && !validID(source[1])) {
		return false, badArgs("eval requires (run ID | snapshot PATH) --rules PATH")
	}
	rules, err := readRules(*path)
	if err != nil {
		return false, err
	}
	var snapshot recording.Snapshot
	if source[0] == "snapshot" {
		loaded, err := loadSnapshotFile(ctx, source[1])
		if err != nil {
			return false, err
		}
		if loaded.Format != snapshotfile.ReplaySnapshot {
			return false, errors.New("Diagnostic Export cannot be evaluated; use a Replay Snapshot")
		}
		snapshot = loaded.Snapshot
	} else {
		store, closeDB, err := connect(ctx)
		if err != nil {
			return false, err
		}
		defer closeDB()
		snapshot, err = store.Snapshot(ctx, source[1])
		if err != nil {
			return false, err
		}
	}
	trace, err := inspect.Build(snapshot)
	if err != nil {
		return false, err
	}
	result, err := evaluate.Evaluate(trace, rules, credentials()...)
	if err != nil {
		return false, err
	}
	writer := bufio.NewWriter(evalWriter{out})
	if *asJSON {
		if err := json.NewEncoder(writer).Encode(result); err != nil {
			return false, err
		}
	} else {
		printEval(writer, result)
	}
	if err := writer.Flush(); err != nil {
		return false, err
	}
	return result.Passed(), nil
}

// Large reports can bypass the buffer, so check short writes at the destination.
type evalWriter struct{ out io.Writer }

func (w evalWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	if n < len(p) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

func readRules(path string) (evaluate.RuleSet, error) {
	file, err := os.Open(path)
	if err != nil {
		return evaluate.RuleSet{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, snapshotfile.MaxFileBytes+1))
	if err != nil {
		return evaluate.RuleSet{}, err
	}
	if len(data) > snapshotfile.MaxFileBytes {
		return evaluate.RuleSet{}, badArgs("rule configuration exceeds 16 MiB")
	}
	rules, err := evaluate.ParseConfig(data)
	if err != nil {
		return evaluate.RuleSet{}, usageError{err}
	}
	return rules, nil
}

func verdict(passed bool) string {
	if passed {
		return "PASS"
	}
	return "FAIL"
}

// The buffered writer retains the first output error until Flush.
func printEval(out *bufio.Writer, r evaluate.EvalResult) {
	fmt.Fprintf(out, "Run %q\nRecording %s\n\nEvaluation %s\n", r.RunID, r.RecordingStatus, verdict(r.Passed()))
	fmt.Fprintf(out, "Rules %d | Passed %d | Failed %d | Issues %d\n\n", len(r.Results), r.PassedCount(), len(r.Results)-r.PassedCount(), r.IssueCount())
	for _, rule := range r.Results {
		fmt.Fprintf(out, "[%s] %q (%s)", verdict(rule.Passed()), rule.ID, rule.Type)
		if rule.Tool != "" {
			fmt.Fprintf(out, " tool=%q", rule.Tool)
		}
		fmt.Fprintln(out)
		if o := rule.Observation; o != nil {
			fmt.Fprintf(out, "  Observed %d", o.Observed)
			if o.Min != nil {
				fmt.Fprintf(out, " | Minimum %d", *o.Min)
			}
			if o.Max != nil {
				fmt.Fprintf(out, " | Limit %d", *o.Max)
			}
			if t := o.Tokens; t != nil {
				fmt.Fprintf(out, " | Coverage %s | Reported calls %d | Missing %d", t.Status, t.ReportedCalls, t.MissingCalls)
			}
			fmt.Fprintln(out)
			// Missing usage already has its own issue unless the reported sum exceeds the limit.
			if len(rule.Issues) > 0 && rule.Issues[0].Reason == evaluate.AssertionFailed {
				for _, at := range o.MissingUsage {
					fmt.Fprint(out, "  Missing usage")
					printLocation(out, at)
				}
			}
		}
		for _, issue := range rule.Issues {
			fmt.Fprintf(out, "  %s | %s | expected %s | actual %s", issue.Reason, issue.Message, issue.Expected, issue.Actual)
			printLocation(out, issue.Location)
		}
	}
}

func printLocation(out io.Writer, at evaluate.Location) {
	if at.StepIndex != nil {
		fmt.Fprintf(out, " | Step %d, Sequence %d, CallID %q", *at.StepIndex+1, at.StartedSequence, at.CallID)
	}
	fmt.Fprintf(out, " | %q\n", at.Path)
}
