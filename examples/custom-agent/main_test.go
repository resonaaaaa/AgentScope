package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/analysis/diff"
	"github.com/resonaaaaa/AgentScope/analysis/evaluate"
	"github.com/resonaaaaa/AgentScope/analysis/inspect"
	"github.com/resonaaaaa/AgentScope/provider/deepseek"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/storage/memory"
	"github.com/resonaaaaa/AgentScope/storage/mysql"
	"github.com/resonaaaaa/AgentScope/trace"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func record(t *testing.T, o options, p model) (trace.Trace, []as.ExecutionEvent) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	db := memory.New()
	a := &agent{client: &client{options: o}, provider: p}
	_, err := a.execute(ctx, as.ScopeConfig{Mode: as.ModeRecord, Recorder: db}, "")
	check(t, err)
	events, err := db.Snapshot(ctx, a.run.ID())
	check(t, err)
	tr, err := trace.FromEvents(a.run.ID(), events)
	check(t, err)
	if !tr.Complete() || tr.Outcome.Status != as.RunStatusSucceeded {
		t.Fatal("incomplete")
	}
	if o.lifecycle {
		if len(events) != 2 || a.models.Load() != 2 || a.tools.Load() != 2 {
			t.Fatal("lifecycle only")
		}
		return tr, events
	}
	if len(events) != 13 || len(tr.Steps) != 4 || a.tools.Load() != 2 || p == nil && a.models.Load() != 2 {
		t.Fatal("unexpected executions")
	}
	for i, e := range events {
		if e.Sequence != uint64(i+1) {
			t.Fatal("sequence")
		}
	}
	plan := tr.Steps[0]
	if plan.ModelKey != "planner/step-1" || tr.Steps[3].ModelKey != "planner/step-2" || len(plan.Frames) != 3 || tr.Usage().Confirmed != 10 {
		t.Fatal("model evidence")
	}
	for _, step := range tr.Steps[1:3] {
		if step.SourceModelCallID != plan.CallID || step.Start.Sequence < 7 || step.Start.Sequence > 8 || step.End.Sequence < 9 || step.End.Sequence > 10 {
			t.Fatal("missing overlap")
		}
		left := step.ToolCallID == "left"
		if (step.End.Sequence == 9) != (left != o.reverse) {
			t.Fatal("wrong completion order")
		}
		want := "4"
		if left {
			want = "1"
			if o.changed {
				want = "9"
			}
		}
		if string(step.Output) != want {
			t.Fatal("output associated with wrong call")
		}
	}
	var buf bytes.Buffer
	check(t, snapshotfile.WriteSDKSnapshot(&buf, events))
	file, err := snapshotfile.LoadSDKSnapshot(ctx, &buf)
	check(t, err)
	verifyCopy(t, file, events)
	b := &agent{client: &client{options: options{reverse: !o.reverse, changed: o.changed}}}
	_, err = b.execute(ctx, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: file}, file.RunID())
	check(t, err)
	if b.tools.Load()+b.models.Load() != 0 || !reflect.DeepEqual(a.frames, b.frames) {
		t.Fatal("replay executed backend or changed frames")
	}
	return tr, events
}

func verifyCopy(t *testing.T, reader as.SnapshotReader, want []as.ExecutionEvent) {
	for range 2 {
		got, err := reader.Snapshot(t.Context(), want[0].RunID)
		check(t, err)
		if !reflect.DeepEqual(want, got) {
			t.Fatal("event bytes/order changed")
		}
		got[0].Payload[0] ^= 1
	}
}
func TestTwoRounds(t *testing.T) {
	record(t, options{lifecycle: true}, nil)
	base, events := record(t, options{}, nil)
	reversed, _ := record(t, options{registry: true, reverse: true}, nil)
	split, _ := record(t, options{split: true}, nil)
	changed, _ := record(t, options{changed: true}, nil)
	for _, pair := range diff.Align(base, reversed) {
		if pair.Match != "stable" || len(pair.Changes) != 0 {
			t.Fatal(pair)
		}
	}
	if got := diff.Align(base, split)[0].Changes; !slices.Equal(got, []string{"frames[0]"}) {
		t.Fatal(got)
	}
	pairs := diff.Align(base, changed)
	if !slices.Contains(pairs[0].Changes, "response.message.tool_calls") {
		t.Fatal(pairs)
	}
	for i, tool := range base.Steps[1:3] {
		if slices.Contains(pairs[i+1].Changes, "tool.arguments") != (tool.ToolCallID == "left") {
			t.Fatal(pairs)
		}
	}
	for _, limit := range []int64{1, 2} {
		verdict := evaluate.CheckBudget(base, evaluate.Budget{MaxTools: &limit, MaxModels: &limit})
		if (verdict.Status == "passed") != (limit == 2) {
			t.Fatal(verdict)
		}
	}
	partial, err := trace.FromEvents(base.RunID, events[:6])
	check(t, err)
	zero := int64(0)
	if v := evaluate.CheckBudget(partial, evaluate.Budget{MaxTools: &zero}); len(v.ToolStarts) != 0 || v.Status != "insufficient_evidence" {
		t.Fatal(v)
	}
	// Truncate the final model call. The first round remains independently usable.
	var buf bytes.Buffer
	check(t, snapshotfile.WriteSDKSnapshot(&buf, events[:11]))
	file, err := snapshotfile.LoadSDKSnapshot(t.Context(), &buf)
	check(t, err)
	s, err := as.NewScope(as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: file})
	check(t, err)
	ctx := t.Context()
	r, err := s.StartRun(ctx, as.RunOptions{ReplaySourceRunID: base.RunID})
	check(t, err)
	a := agent{client: &client{}, run: r, provider: &client{}}
	plan, ref, err := a.stream(ctx, *base.Steps[0].Request)
	check(t, err)
	bad := plan.Message.ToolCalls[0]
	bad.Arguments = []byte(`{"n":3}`)
	if _, err = r.ExecuteTool(ctx, ref, bad, nil); !errors.Is(err, as.ErrToolCallMismatch) {
		t.Fatal(err)
	}
	for _, call := range plan.Message.ToolCalls {
		_, err = r.ExecuteTool(ctx, ref, call, nil)
		check(t, err)
		if _, err = r.ExecuteTool(ctx, ref, call, nil); !errors.Is(err, as.ErrReplayAlreadyConsumed) {
			t.Fatal(err)
		}
	}
	_, _, err = r.ModelCall(ctx, *base.Steps[3].Request, nil, as.ModelCallOptions{InvocationKey: "planner/step-2"})
	if !errors.Is(err, as.ErrRecordingIntegrity) {
		t.Fatal(err)
	}
	check(t, r.Finish(ctx, as.RunOutcome{Status: as.RunStatusCancelled}))
	check(t, s.Close())
}

func TestMySQLSameHistory(t *testing.T) {
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("dedicated test database required")
	}
	_, events := record(t, options{reverse: true}, nil)
	ctx := t.Context()
	check(t, mysql.MigrateUp(ctx, dsn))
	db, err := mysql.Open(ctx, dsn)
	check(t, err)
	defer db.Close()
	for _, e := range events {
		check(t, db.Append(ctx, e))
		check(t, db.Append(ctx, e))
	}
	verifyCopy(t, db, events)
}

func TestDeepSeekParity(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool
			Messages []as.Message
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("request")
			return
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"left","function":{"name":"square","arguments":"{"}},{"index":1,"id":"right","function":{"name":"square","arguments":"{"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"n\":1}"}},{"index":1,"function":{"arguments":"\"n\":2}"}}]},"finish_reason":"tool_calls"}]}

data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}

data: [DONE]

`)
		} else {
			if len(req.Messages) != 4 || req.Messages[2].ToolCallID != "left" || req.Messages[3].Content != "4" {
				t.Error("message order")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"1,4"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`)
		}
	}))
	defer server.Close()
	httpClient, err := deepseek.NewClient("local", server.URL, server.Client())
	check(t, err)
	adapter, err := deepseek.NewAdapter(httpClient)
	check(t, err)
	a, _ := record(t, options{}, nil)
	b, _ := record(t, options{registry: true}, adapter)
	for _, pair := range diff.Align(a, b) {
		if pair.Match != "stable" || len(pair.Changes) > 0 {
			t.Fatal(pair)
		}
	}
}

func TestProviderFailureParity(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "synthetic outage", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	c, err := deepseek.NewClient("local", server.URL, server.Client())
	check(t, err)
	adapter, err := deepseek.NewAdapter(c)
	check(t, err)
	custom := as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
		return as.ModelResponse{}, &deepseek.APIError{StatusCode: 503}
	})
	var recorded []trace.Trace
	for _, exec := range []as.ModelExecutor{adapter, custom} {
		ctx := t.Context()
		db := memory.New()
		scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: db})
		check(t, err)
		r, err := scope.StartRun(ctx, as.RunOptions{})
		check(t, err)
		_, _, err = r.ModelCall(ctx, as.ModelRequest{Model: "local", Messages: []as.Message{{Role: as.RoleUser, Content: "plan"}}}, exec, as.ModelCallOptions{InvocationKey: "failed"})
		if err == nil {
			t.Fatal("expected provider failure")
		}
		check(t, r.Finish(ctx, as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Code: "model", Message: "unavailable"}}))
		check(t, scope.Close())
		events, err := db.Snapshot(ctx, r.ID())
		check(t, err)
		tr, err := trace.FromEvents(r.ID(), events)
		check(t, err)
		if len(events) != 4 || len(tr.Steps) != 1 || tr.Steps[0].Failure == nil || tr.Steps[0].Failure.Code != "deepseek.http.503" || tr.Outcome.Status != as.RunStatusFailed {
			t.Fatal("failed call or outcome lost", tr.Steps[0].Failure)
		}
		recorded = append(recorded, tr)
	}
	if pair := diff.Align(recorded[0], recorded[1])[0]; pair.Match != "stable" || len(pair.Changes) != 0 {
		t.Fatal(pair)
	}
}

type interrupted struct{ read bool }

func (s *interrupted) Recv() (as.Chunk, error) {
	if s.read {
		return as.Chunk{}, io.ErrUnexpectedEOF
	}
	s.read = true
	return as.Chunk{Delta: as.ChunkDelta{Content: "seen-PRIVATE_MARKER"}}, nil
}
func (*interrupted) Close() error { return nil }

func TestStreamEvidence(t *testing.T) {
	for _, cause := range []error{io.ErrUnexpectedEOF, as.ErrModelStreamClosed, context.Canceled} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		db := memory.New()
		scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: db})
		check(t, err)
		r, err := scope.StartRun(ctx, as.RunOptions{})
		check(t, err)
		st, _, err := r.StreamModelCall(ctx, as.ModelRequest{}, as.StreamingModelFunc(func(context.Context, as.ModelRequest) (as.ModelStream, error) { return new(interrupted), nil }), as.ModelCallOptions{InvocationKey: "planner/step-1"})
		check(t, err)
		_, err = st.Recv()
		check(t, err)
		if cause == context.Canceled {
			cancel()
		} else if cause == as.ErrModelStreamClosed {
			check(t, st.Close())
		}
		_, err = st.Recv()
		if !errors.Is(err, cause) {
			t.Fatal(err)
		}
		check(t, st.Close())
		check(t, r.Finish(ctx, as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Code: "read", Message: "interrupted"}}))
		check(t, scope.Close())
		events, err := db.Snapshot(t.Context(), r.ID())
		check(t, err)
		tr, err := trace.FromEvents(r.ID(), events)
		check(t, err)
		report := inspect.Describe(tr, "PRIVATE_MARKER")
		data, err := json.Marshal(report)
		check(t, err)
		if len(report.Steps) != 1 || len(report.Steps[0].Frames) != 1 || report.Steps[0].Stage != "model_stream_recv" || report.Steps[0].Prefix == "" || bytes.Contains(data, []byte("PRIVATE_MARKER")) {
			t.Fatal("invalid prefix or disclosure")
		}
		offline, err := as.NewScope(as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: db})
		check(t, err)
		rr, err := offline.StartRun(t.Context(), as.RunOptions{ReplaySourceRunID: r.ID()})
		check(t, err)
		replay, _, err := rr.StreamModelCall(t.Context(), as.ModelRequest{}, nil, as.ModelCallOptions{InvocationKey: "planner/step-1"})
		check(t, err)
		frame, err := replay.Recv()
		check(t, err)
		if frame.Delta.Content != "seen-PRIVATE_MARKER" {
			t.Fatal("missing replay prefix")
		}
		_, err = replay.Recv()
		if cause == io.ErrUnexpectedEOF {
			var recorded as.SemanticError
			if !errors.As(err, &recorded) || recorded.ErrorCode() != "execution" {
				t.Fatal("unexpected restored error", err)
			}
		} else if !errors.Is(err, cause) {
			t.Fatal(err)
		}
		check(t, replay.Close())
		check(t, rr.Finish(t.Context(), as.RunOutcome{Status: as.RunStatusCancelled}))
		check(t, offline.Close())
	}
}
