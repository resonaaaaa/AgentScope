package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	mysqlstorage "github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/regression"
)

func runTest(ctx context.Context, args []string, out io.Writer) (int, error) {
	fs := flagSet("test")
	path := fs.String("suite", "", "JSON suite configuration")
	asJSON := fs.Bool("json", false, "output JSON")
	positional, err := parseFlags(fs, args)
	if err != nil {
		return 0, err
	}
	if len(positional) != 0 || strings.TrimSpace(*path) == "" {
		return 0, badArgs("test requires --suite PATH")
	}
	data, err := readConfig(*path)
	if err != nil {
		var usage usageError
		if errors.As(err, &usage) {
			return 0, err
		}
		return 0, errors.New("could not read the suite file")
	}
	suite, err := regression.ParseSuite(data)
	if err != nil {
		return 0, usageError{err}
	}

	var store *mysqlstorage.Recorder
	var dbErr error
	if suite.NeedsMySQL() {
		var closeDB func()
		store, closeDB, dbErr = connect(ctx)
		var usage usageError
		if errors.As(dbErr, &usage) {
			return 0, dbErr
		}
		if closeDB != nil {
			defer closeDB()
		}
	}
	resolve := func(ctx context.Context, source regression.Source) (regression.Resolution, error) {
		if source.Kind == regression.RunSource {
			if dbErr != nil {
				return regression.Resolution{}, dbErr
			}
			snapshot, err := store.Snapshot(ctx, source.RunID)
			return regression.Resolution{Snapshot: snapshot}, err
		}
		file := source.Path
		if !filepath.IsAbs(file) {
			file = filepath.Join(filepath.Dir(*path), file)
		}
		loaded, err := loadSnapshotFile(ctx, file)
		return regression.Resolution{Snapshot: loaded.Snapshot, Format: loaded.Format}, err
	}
	result, err := suite.Run(ctx, resolve, credentials()...)
	if err != nil {
		return 0, err
	}
	if err := writeReport(out, *asJSON, result, func(w *bufio.Writer) { printSuite(w, result) }); err != nil {
		return 0, err
	}
	counts := result.Counts()
	if counts.Errors != 0 {
		return 3, nil
	}
	if counts.Failed != 0 {
		return 1, nil
	}
	return 0, nil
}

func printSuite(out *bufio.Writer, result regression.SuiteResult) {
	c := result.Counts()
	fmt.Fprintf(out, "Suite %s | Cases %d | Passed %d | Failed %d | Errors %d\n", verdict(result.Passed()), c.Total, c.Passed, c.Failed, c.Errors)
	for _, item := range result.Cases {
		fmt.Fprintf(out, "\n[%s] %q\n", strings.ToUpper(string(item.Status)), item.ID)
		if item.Evaluation != nil {
			printEval(out, *item.Evaluation)
		}
		if item.Diff != nil {
			fmt.Fprintf(out, "Diff changes %d\n", item.Diff.ChangeCount)
			if first := item.Diff.FirstDivergence; first != nil {
				if first.RunResult {
					fmt.Fprintln(out, "First divergence | Run result")
				} else if first.StepIndex != nil {
					step := item.Diff.StepDiffs[*first.StepIndex]
					fmt.Fprintf(out, "First divergence | Aligned Step %d", *first.StepIndex+1)
					if step.Baseline != nil {
						fmt.Fprintf(out, " | Baseline Sequence %d", step.Baseline.StartedSequence)
					}
					if step.Candidate != nil {
						fmt.Fprintf(out, " | Candidate Sequence %d", step.Candidate.StartedSequence)
					}
					fmt.Fprintln(out)
				}
			}
		}
		if item.Error != nil {
			fmt.Fprintf(out, "  %s | %s | %s\n", item.Error.Stage, item.Error.Kind, item.Error.Message)
		}
	}
}

// writeReport reports failures both within and beyond the buffer.
func writeReport(out io.Writer, asJSON bool, result any, plain func(*bufio.Writer)) error {
	writer := bufio.NewWriter(evalWriter{out})
	if asJSON {
		if err := json.NewEncoder(writer).Encode(result); err != nil {
			return err
		}
	} else {
		plain(writer)
	}
	return writer.Flush()
}
