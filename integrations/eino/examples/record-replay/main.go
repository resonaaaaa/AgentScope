// Export a complete record, then run the same exchange without a provider.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/integrations/eino/examples/internal/sample"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func main() {
	if err := demo(context.Background()); err != nil {
		log.Fatal(err)
	}
}
func demo(ctx context.Context) error {
	store := new(recording.InMemoryRecorder).SDK()
	id, original, err := sample.Exchange(ctx, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "")
	if err != nil {
		return err
	}
	events, err := store.Snapshot(ctx, id)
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
	_, replay, err := sample.Exchange(ctx, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: history}, id)
	if err != nil {
		return err
	}
	if replay != original {
		return errors.New("different answer")
	}
	fmt.Println(replay)
	return nil
}
