package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	analysis "github.com/resonaaaaa/AgentScope/analysis/diff"
)

func sdkKind(kind string) bool { return kind == "sdk-run" || kind == "sdk-snapshot" }

func diffSDK(ctx context.Context, args []string, out io.Writer, asJSON, show bool) error {
	if !sdkKind(args[0]) || !sdkKind(args[2]) {
		return badArgs("SDK diff requires two SDK sources")
	}
	a, err := loadSDK(ctx, args[0], args[1])
	if err != nil {
		return fmt.Errorf("baseline: %w", err)
	}
	b, err := loadSDK(ctx, args[2], args[3])
	if err != nil {
		return fmt.Errorf("candidate: %w", err)
	}
	pairs := analysis.Align(a, b)
	if asJSON {
		return json.NewEncoder(out).Encode(pairs)
	}
	for _, p := range pairs {
		if !show && p.Match == "stable" && !p.Reordered && len(p.Changes) == 0 {
			continue
		}
		if _, err := fmt.Fprintf(out, "%s left=%d right=%d reordered=%t changes=%v\n", p.Match, p.Left, p.Right, p.Reordered, p.Changes); err != nil {
			return err
		}
	}
	return nil
}
