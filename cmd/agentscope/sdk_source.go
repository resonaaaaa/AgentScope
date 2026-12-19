package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"

	analysis "github.com/resonaaaaa/AgentScope/analysis/inspect"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/trace"
)

func loadSDK(ctx context.Context, kind, ref string) (trace.Trace, error) {
	switch kind {
	case "sdk-run":
		if !validID(ref) {
			return trace.Trace{}, badArgs("invalid SDK run ID")
		}
		store, closeDB, err := connect(ctx)
		if err != nil {
			return trace.Trace{}, err
		}
		defer closeDB()
		events, err := store.SDK().Snapshot(ctx, ref)
		if err != nil {
			return trace.Trace{}, err
		}
		return trace.FromEvents(ref, events)
	case "sdk-snapshot":
		f, err := os.Open(ref)
		if err != nil {
			return trace.Trace{}, err
		}
		defer f.Close()
		src, err := snapshotfile.LoadSDKSnapshot(ctx, f)
		if err != nil {
			return trace.Trace{}, err
		}
		events, err := src.Snapshot(ctx, src.RunID())
		if err != nil {
			return trace.Trace{}, err
		}
		return trace.FromEvents(src.RunID(), events)
	default:
		return trace.Trace{}, badArgs("expected sdk-run or sdk-snapshot")
	}
}

func inspectSDK(ctx context.Context, args []string, out io.Writer, asJSON bool) error {
	tr, err := loadSDK(ctx, args[0], args[1])
	if err != nil {
		return err
	}
	report := analysis.Describe(tr, credentials()...)
	if asJSON {
		return json.NewEncoder(out).Encode(report)
	}
	if _, err = fmt.Fprintf(out, "SDK %s complete=%t missing_run_end=%t tokens=%d missing_usage=%d\n", report.Status, report.Complete, report.MissingRunEnd, report.Usage.Confirmed, report.Usage.Missing); err != nil {
		return err
	}
	for _, c := range report.Steps {
		if _, err = fmt.Fprintf(out, "%s start=%d end=%d status=%s source=%d frames=%v prefix=%q\n", c.Kind, c.Start, c.End, c.Status, c.Source, c.Frames, c.Prefix); err != nil {
			return err
		}
	}
	return nil
}
