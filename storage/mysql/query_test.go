package mysql_test

import (
	"context"
	"encoding/json"
	"errors"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/storage/mysql"
	"github.com/resonaaaaa/AgentScope/storage/query"
	"os"
	"testing"
	"time"
)

func TestQuery(t *testing.T) {
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated MySQL")
	}
	ctx := t.Context()
	if err := mysql.MigrateUp(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	db, err := mysql.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := time.Now().UTC()
	prefix := "query" + at.Format("20060102150405.000000000")
	for _, suffix := range []string{"a", "b", "c"} {
		id := prefix + suffix
		payload, _ := json.Marshal(as.RunOptions{AgentType: prefix, AgentVersion: "one", Input: as.JSONEvidence([]byte("null"))})
		start := as.ExecutionEvent{RunID: id, At: at, EventID: "start", Kind: as.EventRunStarted, Sequence: 1, Payload: payload}
		if err = db.Append(ctx, start); err != nil {
			t.Fatal(err)
		}
		conflict := start
		conflict.At = at.Add(1)
		if err = db.Append(ctx, conflict); !errors.Is(err, as.ErrRecordingIntegrity) {
			t.Fatal("accepted changed retry", err)
		}
		if suffix == "c" {
			continue
		}
		payload, _ = json.Marshal(as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.JSONEvidence([]byte("0"))})
		end := as.ExecutionEvent{RunID: id, EventID: "end", At: at.Add(1), Kind: as.EventRunFinished, Sequence: 2, Payload: payload}
		for range 2 {
			if err = db.Append(ctx, end); err != nil {
				t.Fatal(err)
			}
		}
	}
	filter := query.Filter{AgentType: prefix, Status: "succeeded", Limit: 1, From: at, Until: at.Add(1)}
	for _, suffix := range []string{"b", "a"} {
		p, err := db.ListRuns(ctx, filter)
		if err != nil || len(p.Runs) != 1 {
			t.Fatal(err, p)
		}
		v := p.Runs[0]
		if v.RunID != prefix+suffix || !v.Complete || !v.StartedAt.Equal(at) || !v.FinishedAt.Equal(at.Add(1)) || v.LastSequence != 2 || (p.Next == nil) != (suffix == "a") {
			t.Fatal(p)
		}
		filter.Before = p.Next
	}
	filter.Status = "running"
	p, err := db.ListRuns(ctx, filter)
	if err != nil || len(p.Runs) != 1 || p.Runs[0].Complete || p.Runs[0].FinishedAt != nil {
		t.Fatal(err, p)
	}
	filter.From = at.Add(-1)
	filter.Until = at
	if p, err := db.ListRuns(ctx, filter); err != nil || len(p.Runs) != 0 {
		t.Fatal(err, p)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = db.ListRuns(cancelled, filter); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
