package agentscope_test

import (
	"context"
	"errors"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/storage/memory"
	"io"
	"os"
	"testing"
)

func TestStrictReplay(t *testing.T) {
	ctx := t.Context()
	store := memory.New()
	s, _ := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: store})
	opts := as.RunOptions{Input: as.JSONEvidence([]byte("null")), AgentType: "agent", AgentVersion: "1", Config: []byte("{}")}
	run, err := s.StartRun(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.Input.Data[0] = 'X'
	opts.Config[0] = 'X'
	opts.Input = as.JSONEvidence([]byte("null"))
	opts.Config = []byte("{}")
	calls := 0
	call := func(r *as.Run, k, name string) error {
		_, _, err := r.ModelCall(ctx, as.ModelRequest{Model: name}, as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
			calls++
			return as.ModelResponse{}, nil
		}), as.ModelCallOptions{InvocationKey: as.ModelInvocationKey(k)})
		return err
	}
	out := as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.JSONEvidence([]byte("0"))}
	if call(run, "a", "m") != nil || call(run, "b", "m") != nil || run.Finish(ctx, out) != nil || s.Close() != nil {
		t.Fatal("record")
	}
	s, _ = as.NewScope(as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: store})
	opts.ReplaySourceRunID = run.ID()
	start := func() *as.Run {
		r, err := s.StartRun(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := start()
	if call(r, "b", "m") != nil || call(r, "a", "m") != nil || r.Finish(ctx, out) != nil {
		t.Fatal("default order")
	}
	opts.StrictReplay = true
	bad := opts
	bad.Input = nil
	if _, err = s.StartRun(ctx, bad); !errors.Is(err, as.ErrReplayMismatch) {
		t.Fatal(err)
	}
	r = start()
	if !errors.Is(call(r, "b", "m"), as.ErrReplayMismatch) || !errors.Is(call(r, "a", "wrong"), as.ErrReplayMismatch) {
		t.Fatal("mismatch")
	}
	if call(r, "a", "m") != nil || call(r, "b", "m") != nil || !errors.Is(r.Finish(ctx, out), as.ErrReplayMismatch) {
		t.Fatal("retry or lost first deviation")
	}
	if d := r.FirstDivergence(); d == nil || d.Sequence != 2 || d.Path != "call.order" {
		t.Fatal(d)
	}
	r = start()
	if call(r, "a", "m") != nil || !errors.Is(r.Finish(ctx, out), as.ErrReplayMismatch) || r.FirstDivergence().Sequence != 4 {
		t.Fatal("unconsumed tail")
	}
	r = start()
	out.Output = nil
	if call(r, "a", "m") != nil || call(r, "b", "m") != nil || !errors.Is(r.Finish(ctx, out), as.ErrReplayMismatch) || r.FirstDivergence().Path != "output" {
		t.Fatal("missing output")
	}
	if calls != 2 || s.Close() != nil {
		t.Fatal("replay executed model or leaked run")
	}
}

func TestStrictStreamOrder(t *testing.T) {
	ctx := t.Context()
	f, err := os.Open("../testdata/snapshots/interleaved.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	snap, err := snapshotfile.LoadSDKSnapshot(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := as.NewScope(as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: snap})
	for _, early := range []bool{false, true} {
		r, err := s.StartRun(ctx, as.RunOptions{StrictReplay: true, ReplaySourceRunID: snap.RunID(), Input: as.TextEvidence("stock"), Config: []byte("{}"), AgentType: "fixture", AgentVersion: "1"})
		if err != nil {
			t.Fatal(err)
		}
		open := func(key as.ModelInvocationKey) *as.ModelCallStream {
			st, _, err := r.StreamModelCall(ctx, as.ModelRequest{Model: "local"}, nil, as.ModelCallOptions{InvocationKey: key})
			if err != nil {
				t.Fatal(err)
			}
			return st
		}
		a, b := open("a"), open("b")
		for _, k := range []as.ToolInvocationKey{"0", "1", "2", "3"} {
			if _, err := r.ExecuteToolDirect(ctx, k, as.ToolCallRequest{Name: "count", Arguments: []byte("{}")}, nil); err != nil {
				t.Fatal(err)
			}
		}
		// Reverse the recorded completion order while preserving start order.
		for _, st := range []*as.ModelCallStream{a, b} {
			if !early {
				for {
					_, err := st.Recv()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
		}
		err = r.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.JSONEvidence([]byte(`{"value":null,"stock":42}`))})
		if early && !errors.Is(err, as.ErrReplayMismatch) || !early && err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
