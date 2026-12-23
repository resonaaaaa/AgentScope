// Copy this file to an external module to check the public import paths and replay.
package main_test

import (
	"context"
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/agentscopetest"
	newdiff "github.com/resonaaaaa/AgentScope/analysis/diff"
	neweval "github.com/resonaaaaa/AgentScope/analysis/evaluate"
	current "github.com/resonaaaaa/AgentScope/analysis/inspect"
	eino "github.com/resonaaaaa/AgentScope/integrations/eino"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/storage/memory"
	"github.com/resonaaaaa/AgentScope/storage/mysql"
	"github.com/resonaaaaa/AgentScope/storage/query"
	"github.com/resonaaaaa/AgentScope/trace"
)

var (
	_ as.Recorder       = (*mysql.Store)(nil)
	_ as.SnapshotReader = (*mysql.Store)(nil)
	_ query.Reader      = (*mysql.Store)(nil)
	_                   = eino.NewChatModel
)

func TestConsumer(t *testing.T) {
	ctx := t.Context()
	store := memory.New()
	var id string
	for _, mode := range []as.Mode{as.ModeRecord, as.ModeReplay} {
		cfg := as.ScopeConfig{Mode: mode}
		if mode == as.ModeRecord {
			cfg.Recorder = store
		} else {
			cfg.SnapshotReader = store
		}
		s, err := as.NewScope(cfg)
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.StartRun(ctx, as.RunOptions{ReplaySourceRunID: id})
		if err != nil {
			t.Fatal(err)
		}
		var model as.ModelExecutor
		if mode == as.ModeRecord {
			model = as.ModelExecutorFunc(func(_ context.Context, _ as.ModelRequest) (as.ModelResponse, error) {
				return as.ModelResponse{Message: as.Message{Content: "ok"}}, nil
			})
		}
		got, _, err := r.ModelCall(ctx, as.ModelRequest{}, model, as.ModelCallOptions{InvocationKey: "one"})
		if err != nil || got.Message.Content != "ok" {
			t.Fatalf("%s: %v %+v", mode, err, got)
		}
		if err = r.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded}); err != nil {
			t.Fatal(err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		id = r.ID()
		if mode == as.ModeRecord {
			events, err := store.Snapshot(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			tr, err := trace.FromEvents(id, events)
			if err != nil {
				t.Fatal(err)
			}
			if !current.Describe(tr).Complete {
				t.Fatal("missing end")
			}
			report, err := newdiff.Compare(tr, tr)
			if err != nil || report.ChangeCount() != 0 {
				t.Fatal(err)
			}
			one := int64(1)
			rules, err := neweval.Compile([]neweval.Rule{{ID: "calls", Type: neweval.BudgetModelCalls, Max: &one}})
			if err != nil {
				t.Fatal(err)
			}
			result := regression.EvaluateCase(ctx, "consumer", regression.Resolution{Events: events}, &rules, nil)
			agentscopetest.RequirePass(t, result, nil)
		}
	}
}
