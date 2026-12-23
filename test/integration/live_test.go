package integration

import (
	"context"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/provider/deepseek"
	"github.com/resonaaaaa/AgentScope/storage/mysql"
	"os"
	"testing"
)

func TestLiveDeepSeekRecordReplay(t *testing.T) {
	if os.Getenv("AGENTSCOPE_LIVE_E2E") != "1" {
		t.Skip("requires explicit live opt-in")
	}
	ctx := t.Context()
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if err := mysql.MigrateUp(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	db, err := mysql.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client, err := deepseek.NewClient(os.Getenv("DEEPSEEK_API_KEY"), os.Getenv("DEEPSEEK_BASE_URL"), nil)
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := deepseek.NewAdapter(client)
	if err != nil {
		t.Fatal(err)
	}
	name := os.Getenv("DEEPSEEK_MODEL")
	if name == "" {
		name = "deepseek-flash"
	}
	var id string
	calls := 0
	for _, mode := range []as.Mode{as.ModeRecord, as.ModeReplay} {
		s, err := as.NewScope(as.ScopeConfig{Mode: mode, Recorder: db, SnapshotReader: db})
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.StartRun(ctx, as.RunOptions{AgentType: "live", AgentVersion: "1", Config: []byte("{}"), Input: as.TextEvidence("Reply OK"), ReplaySourceRunID: id, StrictReplay: id != ""})
		if err != nil {
			t.Fatal(err)
		}
		resp, _, err := r.ModelCall(ctx, as.ModelRequest{Model: name, Parameters: as.ModelParameters{MaxTokens: new(16)}, Messages: []as.Message{{Role: as.RoleUser, Content: "Reply OK"}}}, as.ModelExecutorFunc(func(c context.Context, q as.ModelRequest) (as.ModelResponse, error) {
			calls++
			return adapter.Call(c, q)
		}), as.ModelCallOptions{InvocationKey: "one"})
		if err != nil {
			t.Fatal(err)
		}
		if err = r.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.MessageEvidence(resp.Message)}); err != nil {
			t.Fatal(err)
		}
		id = r.ID()
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
