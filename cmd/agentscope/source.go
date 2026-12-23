package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/resonaaaaa/AgentScope/analysis/diff"
	"github.com/resonaaaaa/AgentScope/analysis/evaluate"
	"github.com/resonaaaaa/AgentScope/analysis/inspect"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/storage/mysql"
	"github.com/resonaaaaa/AgentScope/trace"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

type source struct{ kind, reference string }

func parseSource(command, kind, reference string) (source, error) {
	if kind == "run" && validID(reference) || kind == "snapshot" && strings.TrimSpace(reference) != "" {
		return source{kind, reference}, nil
	}
	return source{}, badArgs(command + " requires run ID or snapshot PATH")
}
func validID(id string) bool { return id != "" && strings.TrimSpace(id) == id && len(id) <= 255 }

func resolve(ctx context.Context, s source) (regression.Resolution, error) {
	var v regression.Resolution
	if s.kind == "run" {
		store, closeDB, err := connect(ctx)
		if err != nil {
			return v, err
		}
		defer closeDB()
		v.Events, err = store.Snapshot(ctx, s.reference)
		return v, err
	}
	file, err := os.Open(s.reference)
	if err != nil {
		return v, err
	}
	defer file.Close()
	snap, err := snapshotfile.LoadSDKSnapshot(ctx, file)
	if err != nil {
		return v, err
	}
	v.Format = snapshotfile.ReplaySnapshot
	v.Events, err = snap.Snapshot(ctx, snap.RunID())
	return v, err
}
func load(ctx context.Context, s source) (trace.Trace, error) {
	v, err := resolve(ctx, s)
	if err != nil {
		return trace.Trace{}, err
	}
	return trace.FromEvents(v.Events[0].RunID, v.Events)
}
func display(out io.Writer, v any, compact bool) error {
	enc := json.NewEncoder(out)
	if !compact {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(v)
}
func runInspect(ctx context.Context, args []string, out io.Writer) error {
	fs := flagSet("inspect")
	compact := fs.Bool("json", false, "compact JSON")
	p, err := parseFlags(fs, args)
	if err != nil || len(p) != 2 {
		return badArgs(usage)
	}
	src, err := parseSource("inspect", p[0], p[1])
	if err != nil {
		return err
	}
	t, err := load(ctx, src)
	if errors.Is(err, snapshotfile.ErrInvalidFile) && src.kind == "snapshot" {
		file, openErr := os.Open(src.reference)
		if openErr != nil {
			return openErr
		}
		defer file.Close()
		view, readErr := snapshotfile.ReadDiagnostic(file)
		if readErr != nil {
			return err
		}
		return display(out, view, *compact)
	}
	if err != nil {
		return err
	}
	return display(out, inspect.Describe(t, credentials()...), *compact)
}
func runDiff(ctx context.Context, args []string, out io.Writer) error {
	fs := flagSet("diff")
	compact := fs.Bool("json", false, "compact JSON")
	show := fs.Bool("show-unchanged", false, "include unchanged pairs")
	p, err := parseFlags(fs, args)
	if err != nil || len(p) != 4 {
		return badArgs(usage)
	}
	a, err := parseSource("diff", p[0], p[1])
	if err != nil {
		return err
	}
	b, err := parseSource("diff", p[2], p[3])
	if err != nil {
		return err
	}
	left, err := load(ctx, a)
	if err != nil {
		return err
	}
	right, err := load(ctx, b)
	if err != nil {
		return err
	}
	report, err := diff.Compare(left, right)
	if err != nil {
		return err
	}
	if !*show && !*compact {
		var pairs []diff.Pair
		for _, pair := range report.Pairs {
			if pair.Match != "stable" || pair.Reordered || len(pair.Changes) > 0 {
				pairs = append(pairs, pair)
			}
		}
		report.Pairs = pairs
	}
	return display(out, report, *compact)
}
func runEval(ctx context.Context, args []string, out io.Writer) (bool, error) {
	fs := flagSet("eval")
	compact := fs.Bool("json", false, "compact JSON")
	path := fs.String("rules", "", "rule file")
	p, err := parseFlags(fs, args)
	if err != nil || len(p) != 2 || *path == "" {
		return false, badArgs(usage)
	}
	src, err := parseSource("eval", p[0], p[1])
	if err != nil {
		return false, err
	}
	data, err := readConfig(*path)
	if err != nil {
		return false, err
	}
	rules, err := evaluate.ParseConfig(data)
	if err != nil {
		return false, usageError{err}
	}
	t, err := load(ctx, src)
	if err != nil {
		return false, err
	}
	res, err := evaluate.Evaluate(t, rules, credentials()...)
	if err != nil {
		return false, err
	}
	return res.Passed(), display(out, res, *compact)
}
func runTest(ctx context.Context, args []string, out io.Writer) (int, error) {
	fs := flagSet("test")
	compact := fs.Bool("json", false, "compact JSON")
	path := fs.String("suite", "", "suite file")
	p, err := parseFlags(fs, args)
	if err != nil || len(p) != 0 || *path == "" {
		return 2, badArgs(usage)
	}
	data, err := readConfig(*path)
	if err != nil {
		return 3, err
	}
	suite, err := regression.ParseSuite(data)
	if err != nil {
		return 2, usageError{err}
	}
	var db *mysql.Store
	var openErr error
	if suite.NeedsMySQL() {
		var closeDB func()
		db, closeDB, openErr = connect(ctx)
		if openErr == nil {
			defer closeDB()
		} else {
			var u usageError
			if errors.As(openErr, &u) {
				return 2, openErr
			}
		}
	}
	res, err := suite.Run(ctx, func(ctx context.Context, s regression.Source) (regression.Resolution, error) {
		if s.Kind == regression.RunSource {
			if openErr != nil {
				return regression.Resolution{}, openErr
			}
			events, err := db.Snapshot(ctx, s.RunID)
			return regression.Resolution{Events: events}, err
		}
		if !filepath.IsAbs(s.Path) {
			s.Path = filepath.Join(filepath.Dir(*path), s.Path)
		}
		return resolve(ctx, source{"snapshot", s.Path})
	}, credentials()...)
	if err != nil {
		return 3, err
	}
	if err = display(out, res, *compact); err != nil {
		return 3, err
	}
	if res.Counts().Errors > 0 {
		return 3, nil
	}
	if !res.Passed() {
		return 1, nil
	}
	return 0, nil
}
func readConfig(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, snapshotfile.MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > snapshotfile.MaxFileBytes {
		return nil, badArgs("configuration exceeds 16 MiB")
	}
	return data, nil
}
