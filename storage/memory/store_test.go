package memory_test

import (
	"testing"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/storage/memory"
)

func TestIndependentCopies(t *testing.T) {
	store := memory.New()
	ctx := t.Context()
	e := as.ExecutionEvent{RunID: "r", EventID: "e", Sequence: 1, At: time.Now(), Kind: as.EventRunStarted, Payload: []byte(`{"ReplaySourceRunID":"","Metadata":null}`)}
	if err := store.Append(ctx, e); err != nil {
		t.Fatal(err)
	}
	e.Payload[0] = '!'
	for range 2 {
		got, err := store.Snapshot(ctx, "r")
		if err != nil || len(got) != 1 || got[0].Payload[0] != '{' {
			t.Fatal(err)
		}
		got[0].Payload[0] = '!'
	}
}
