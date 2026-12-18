package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/resonaaaaa/AgentScope/internal/protection"
	"io"
	"slices"
	"time"

	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/runquery"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func runList(ctx context.Context, args []string, out io.Writer) error {
	fs := flagSet("runs")
	agentType := fs.String("agent-type", "", "agent type filter")
	status := fs.String("status", "", "run status filter")
	recordingStatus := fs.String("recording-status", "", "recording status filter")
	from := fs.String("from", "", "inclusive RFC3339 lower bound")
	to := fs.String("to", "", "exclusive RFC3339 upper bound")
	limit := fs.Int("limit", runquery.DefaultLimit, "page size")
	cursorToken := fs.String("cursor", "", "next page token")
	asJSON := fs.Bool("json", false, "output JSON")
	positional, err := parseFlags(fs, args)
	if err != nil {
		return err
	}
	if len(positional) != 0 {
		return badArgs("runs accepts only options")
	}
	filter := runquery.RunFilter{
		AgentType: *agentType, Status: recording.RunStatus(*status), RecordingStatus: recording.RecordingStatus(*recordingStatus), Limit: *limit,
	}
	for _, bound := range []struct {
		value string
		dst   **time.Time
	}{{*from, &filter.StartedAtFrom}, {*to, &filter.StartedAtTo}} {
		if bound.value == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, bound.value)
		if err != nil {
			return badArgs("time bounds must be RFC3339 timestamp values")
		}
		*bound.dst = &at
	}
	if *cursorToken != "" {
		data, err := base64.RawURLEncoding.DecodeString(*cursorToken)
		if err != nil {
			return badArgs("invalid run cursor")
		}
		filter.Cursor = new(runquery.RunCursor)
		if err := json.Unmarshal(data, filter.Cursor); err != nil {
			return badArgs("invalid run cursor")
		}
	}
	if err := filter.Validate(); err != nil {
		return usageError{err}
	}
	store, closeDB, err := connect(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	page, err := store.ListRuns(ctx, filter)
	if err != nil {
		return err
	}
	return printRunPage(out, page, *asJSON, credentials())
}

func printRunPage(out io.Writer, page runquery.RunPage, asJSON bool, secrets []string) error {
	next := ""
	if data := page.NextCursor; data != nil {
		if protection.ProtectText(data.ID, secrets...) != data.ID {
			return snapshotfile.ErrCredentials
		}
		encoded, err := json.Marshal(data)
		if err != nil {
			return err
		}
		next = base64.RawURLEncoding.EncodeToString(encoded)
	}
	page.Runs = slices.Clone(page.Runs)
	for i := range page.Runs {
		run := &page.Runs[i]
		run.ID = protection.ProtectText(run.ID, secrets...)
		run.AgentType = protection.ProtectText(run.AgentType, secrets...)
		run.AgentVersion = protection.ProtectText(run.AgentVersion, secrets...)
	}
	if asJSON {
		return json.NewEncoder(out).Encode(struct {
			Runs       []recording.RunSummary `json:"runs"`
			NextCursor string                 `json:"next_cursor,omitempty"`
		}{page.Runs, next})
	}
	for _, run := range page.Runs {
		finish := "-"
		if run.FinishedAt != nil {
			finish = run.FinishedAt.Format(time.RFC3339Nano)
		}
		if _, err := fmt.Fprintf(out, "%q %q %q %s/%s start=%s finish=%s\n",
			run.ID, run.AgentType, run.AgentVersion, run.Status, run.RecordingStatus, run.StartedAt.Format(time.RFC3339Nano), finish); err != nil {
			return err
		}
	}
	if next != "" {
		_, err := fmt.Fprintln(out, "Next cursor:", next)
		return err
	}
	if len(page.Runs) == 0 {
		_, err := fmt.Fprintln(out, "No runs found")
		return err
	}
	return nil
}
