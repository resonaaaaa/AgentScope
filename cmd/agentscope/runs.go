package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/storage/query"
	"io"
	"time"
)

func runList(ctx context.Context, args []string, out io.Writer) error {
	fs := flagSet("runs")
	var f query.Filter
	fs.StringVar(&f.AgentType, "agent-type", "", "agent type")
	fs.StringVar(&f.Status, "status", "", "run status")
	fs.IntVar(&f.Limit, "limit", 50, "page limit")
	cursor := fs.String("cursor", "", "next page token")
	from := fs.String("from", "", "inclusive RFC3339")
	to := fs.String("to", "", "exclusive RFC3339")
	compact := fs.Bool("json", false, "compact JSON")
	p, err := parseFlags(fs, args)
	if err != nil || len(p) != 0 {
		return badArgs(usage)
	}
	if *from != "" {
		f.From, err = time.Parse(time.RFC3339Nano, *from)
		if err != nil {
			return badArgs("invalid start")
		}
	}
	if *to != "" {
		f.Until, err = time.Parse(time.RFC3339Nano, *to)
		if err != nil {
			return badArgs("invalid end")
		}
	}
	if *cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(*cursor)
		if err != nil || json.Unmarshal(data, &f.Before) != nil || f.Before == nil {
			return badArgs("invalid cursor")
		}
	}
	if f.Limit <= 0 || f.Validate() != nil {
		return badArgs("invalid filter")
	}
	db, closeDB, err := connect(ctx)
	if err != nil {
		return err
	}
	defer closeDB()
	page, err := db.ListRuns(ctx, f)
	if err != nil {
		return err
	}
	creds := credentials()
	next := ""
	if page.Next != nil && snapshotfile.DisplayText(page.Next.RunID, creds...) == page.Next.RunID {
		raw, _ := json.Marshal(page.Next)
		next = base64.RawURLEncoding.EncodeToString(raw)
	}
	for i := range page.Runs {
		v := &page.Runs[i]
		v.RunID = snapshotfile.DisplayText(v.RunID, creds...)
		v.AgentType = snapshotfile.DisplayText(v.AgentType, creds...)
		v.AgentVersion = snapshotfile.DisplayText(v.AgentVersion, creds...)
	}
	return display(out, map[string]any{"runs": page.Runs, "next_cursor": next}, *compact)
}
