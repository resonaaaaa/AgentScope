// Export a complete record, then run the same graph without a provider.
package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/integrations/eino/examples/research"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func main() {
	if err := demo(context.Background()); err != nil {
		log.Fatal(err)
	}
}
func demo(ctx context.Context) error {
	node, err := research.Tools()
	if err != nil {
		return err
	}
	agent, err := research.New(ctx, research.Mock{}, "mock", node)
	if err != nil {
		return err
	}
	store := new(recording.InMemoryRecorder).SDK()
	original, err := agent.Run(ctx, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "", research.Question, os.Stdout)
	if err != nil {
		return err
	}
	events, err := store.Snapshot(ctx, original.RunID)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err = snapshotfile.WriteSDKSnapshot(&buf, events); err != nil {
		return err
	}
	history, err := snapshotfile.LoadSDKSnapshot(ctx, &buf)
	if err != nil {
		return err
	}
	offline, err := research.New(ctx, nil, "mock", node)
	if err != nil {
		return err
	}
	replay, err := offline.Run(ctx, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: history}, original.RunID, research.Question, os.Stdout)
	if err != nil {
		return err
	}
	if replay.Answer != original.Answer {
		return errors.New("different answer")
	}
	return nil
}
