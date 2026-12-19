package asotel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestUnsampledStreams(t *testing.T) {
	for _, tc := range []struct {
		name      string
		chunks    []as.Chunk
		count     int64
		wantUsage bool
		protocol  bool
	}{
		{"empty", nil, 0, false, false},
		{"empty chunk", []as.Chunk{{}}, 1, false, false},
		{"zero usage", []as.Chunk{{Usage: &as.Usage{}}}, 1, true, false},
		{"invalid after usage", []as.Chunk{{Usage: &as.Usage{PromptTokens: 3}}, {Usage: &as.Usage{}}}, 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			h := setup(t, sdktrace.NeverSample())
			scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeLive}, h.Observer)
			must(t, err)
			r, err := scope.StartRun(ctx, as.RunOptions{})
			must(t, err)
			st, _, err := r.StreamModelCall(ctx, as.ModelRequest{}, &frames{chunks: tc.chunks}, as.ModelCallOptions{})
			must(t, err)
			for {
				_, err = st.Recv()
				if err != nil {
					break
				}
			}
			if tc.protocol && !errors.Is(err, as.ErrModelProtocol) || !tc.protocol && err != io.EOF {
				t.Fatal(err)
			}
			must(t, st.Close())
			must(t, st.Close())
			must(t, r.Finish(ctx, success))
			must(t, scope.Close())
			if len(h.Ended()) != 0 {
				t.Fatal("sampled")
			}
			m := h.metrics(t)
			chunks := m["model.chunks"].(metricdata.Histogram[int64]).DataPoints
			if len(chunks) != 1 || chunks[0].Count != 1 || chunks[0].Sum != tc.count {
				t.Fatal(chunks)
			}
			if (m["model.first_chunk.duration"] != nil) != (tc.count > 0) {
				t.Fatal("first chunk")
			}
			for _, key := range []string{"run.duration", "call.duration", "model.first_chunk.duration"} {
				if key == "model.first_chunk.duration" && tc.count == 0 {
					continue
				}
				d := m[key].(metricdata.Histogram[float64]).DataPoints
				if len(d) != 1 || d[0].Count != 1 || d[0].Sum < 0 {
					t.Fatal(key, d)
				}
			}
			tokens := counters(m, "model.tokens", "token.type")
			if (len(tokens) == 2) != tc.wantUsage || tokens["prompt"] != 0 || tokens["completion"] != 0 {
				t.Fatal(tokens)
			}
		})
	}
}

type writeFunc func(as.ExecutionEvent) error

type brokenHistogram struct{ metric.Float64Histogram }

func (brokenHistogram) Record(context.Context, float64, ...metric.RecordOption) { panic(secret) }

func TestMetricsPanicCannotLeakToSpan(t *testing.T) {
	h := setup(t, sdktrace.AlwaysSample())
	o := h.Observer.(*observer)
	o.metrics.run = brokenHistogram{}
	o.metrics.duration = brokenHistogram{}
	ctx := t.Context()
	scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeLive}, o)
	must(t, err)
	r, err := scope.StartRun(ctx, as.RunOptions{})
	must(t, err)
	_, _, err = r.ModelCall(ctx, as.ModelRequest{}, as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) { return as.ModelResponse{}, nil }), as.ModelCallOptions{})
	must(t, err)
	must(t, r.Finish(ctx, success))
	must(t, scope.Close())
	if len(h.Ended()) != 2 {
		t.Fatal("panic lost terminal notifications")
	}
	for _, s := range h.Ended() {
		if len(s.Events()) > 0 {
			t.Error("unexpected exception event", s.Events())
		}
	}
}

func (f writeFunc) Append(_ context.Context, e as.ExecutionEvent) error { return f(e) }

func TestFailedLogicalCommits(t *testing.T) {
	for _, tc := range []string{"double", "confirmed", "blocked"} {
		t.Run(tc, func(t *testing.T) {
			ctx := t.Context()
			h := setup(t, sdktrace.AlwaysSample())
			n := 0
			var prev as.ExecutionEvent
			writer := writeFunc(func(e as.ExecutionEvent) error {
				if e.Kind == as.EventModelStreamChunk {
					n++
					if tc == "double" {
						return io.ErrShortWrite
					}
					if n == 1 {
						prev = e
						return as.ErrCommitUnknown
					}
					if e.EventID != prev.EventID || e.Sequence != prev.Sequence {
						t.Error("confirmation identity")
					}
					if tc == "blocked" {
						return as.ErrCommitUnknown
					}
				}
				if tc == "double" && e.Kind == as.EventModelCallFinished {
					return io.ErrShortWrite
				}
				return nil
			})
			scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeRecord, Recorder: writer}, h.Observer)
			must(t, err)
			r, err := scope.StartRun(ctx, as.RunOptions{})
			must(t, err)
			st, _, err := r.StreamModelCall(ctx, as.ModelRequest{}, &frames{chunks: []as.Chunk{{}}}, as.ModelCallOptions{InvocationKey: "x"})
			must(t, err)
			_, err = st.Recv()
			if tc == "confirmed" {
				must(t, err)
				if _, err = st.Recv(); err != io.EOF {
					t.Fatal(err)
				}
			} else if !errors.Is(err, as.ErrRecording) {
				t.Fatal(err)
			}
			must(t, st.Close())
			err = r.Finish(ctx, success)
			if tc == "blocked" {
				if !errors.Is(err, as.ErrCommitUnknown) {
					t.Fatal(err)
				}
			} else {
				must(t, err)
			}
			must(t, scope.Close())
			spans := h.Ended()
			if len(spans) != 2 {
				t.Fatal("duplicate end")
			}
			m := h.metrics(t)
			failures := counters(m, "recording.failures", "stage")
			if tc == "confirmed" {
				if len(failures) != 0 || attr(spans[0], "model.chunks") != "1" {
					t.Fatal(failures)
				}
				return
			}
			if failures["chunk_recording"] != 1 || (failures["finished_recording"] == 1) != (tc == "double") || failures["run_finish"] != 0 || m["model.first_chunk.duration"] != nil || attr(spans[0], "model.chunks") != "0" || spans[0].Status().Code != codes.Error {
				t.Fatal(failures)
			}
			if tc == "blocked" && (spans[1].Status().Code != codes.Error || attr(spans[1], "outcome") != "succeeded" || attr(spans[1], "recording") != "failed") {
				t.Fatal("lost run outcome")
			}
		})
	}
}

func TestStatusAndPrivacy(t *testing.T) {
	ctx := t.Context()
	h := setup(t, sdktrace.AlwaysSample())
	scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeRecord, Recorder: writeFunc(func(as.ExecutionEvent) error { return nil })}, h.Observer)
	must(t, err)
	r, err := scope.StartRun(ctx, as.RunOptions{})
	must(t, err)
	call := as.ToolCallRequest{Name: secret, Arguments: []byte("{}")}
	_, err = r.ExecuteToolDirect(ctx, secret, call, as.ToolExecutorFunc(func(context.Context, as.ToolCallRequest) (as.ToolResult, error) {
		return as.ToolResult{Error: &as.ToolError{Code: secret, Message: secret}}, nil
	}))
	must(t, err)
	_, err = r.ExecuteToolDirect(ctx, secret, call, as.ToolExecutorFunc(func(context.Context, as.ToolCallRequest) (as.ToolResult, error) { panic("duplicate") }))
	if !errors.Is(err, as.ErrToolInvocationAlreadyUsed) {
		t.Fatal(err)
	}
	for i, e := range []error{context.Canceled, context.DeadlineExceeded, errors.New(secret)} {
		_, _, err = r.ModelCall(ctx, as.ModelRequest{Model: secret}, as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) { return as.ModelResponse{}, e }), as.ModelCallOptions{InvocationKey: as.ModelInvocationKey(fmt.Sprint(i))})
		if !errors.Is(err, e) {
			t.Fatal(err)
		}
	}
	st, _, err := r.StreamModelCall(ctx, as.ModelRequest{}, &frames{}, as.ModelCallOptions{InvocationKey: "early"})
	must(t, err)
	must(t, st.Close())
	if _, err = st.Result(); !errors.Is(err, as.ErrModelStreamClosed) {
		t.Fatal(err)
	}
	cleanup := errors.New(secret)
	st, _, err = r.StreamModelCall(ctx, as.ModelRequest{}, &frames{closeErr: cleanup}, as.ModelCallOptions{InvocationKey: "cleanup"})
	must(t, err)
	if _, err = st.Recv(); err != io.EOF {
		t.Fatal(err)
	}
	_, err = st.Result()
	must(t, err)
	if !errors.Is(st.Close(), cleanup) {
		t.Fatal("cleanup error lost")
	}
	_, _, err = r.StreamModelCall(ctx, as.ModelRequest{}, as.StreamingModelFunc(func(context.Context, as.ModelRequest) (as.ModelStream, error) { return nil, cleanup }), as.ModelCallOptions{InvocationKey: "open"})
	if !errors.Is(err, cleanup) {
		t.Fatal(err)
	}
	must(t, r.Finish(ctx, as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Code: secret, Message: secret}}))
	must(t, scope.Close())
	spans := h.Ended()
	expected := []string{"business_error", "cancelled", "timeout", "failed", "closed", "succeeded", "failed", "failed"}
	if len(spans) != len(expected) {
		t.Fatal(len(spans))
	}
	for i, s := range spans {
		wantError := i == 2 || i == 3 || i >= 5
		if (s.Status().Code == codes.Error) != wantError || attr(s, "outcome") != expected[i] || strings.Contains(fmt.Sprint(s.Name(), s.Attributes(), s.Events(), s.Status()), secret) {
			t.Fatal(i, s.Status(), s.Attributes())
		}
	}
	if attr(spans[5], "cleanup.failed") != "true" || attr(spans[6], "stage") != "model_execution" || attr(spans[7], "recording") != "succeeded" {
		t.Fatal("lost status")
	}
	if got := counters(h.metrics(t), "call.rejections", "reason"); got["duplicate"] != 1 {
		t.Fatal(got)
	}
}

type history []as.ExecutionEvent

func (e history) Snapshot(context.Context, string) ([]as.ExecutionEvent, error) { return e, nil }
func TestReplayRejectBeforeSpan(t *testing.T) {
	ctx := t.Context()
	var events history
	orig, err := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: writeFunc(func(e as.ExecutionEvent) error { events = append(events, e); return nil })})
	must(t, err)
	r, err := orig.StartRun(ctx, as.RunOptions{})
	must(t, err)
	opts := as.ModelCallOptions{InvocationKey: "plan"}
	_, _, err = r.ModelCall(ctx, as.ModelRequest{}, as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
		return as.ModelResponse{}, context.DeadlineExceeded
	}), opts)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	must(t, r.Finish(ctx, success))
	must(t, orig.Close())
	h := setup(t, sdktrace.AlwaysSample())
	for _, n := range []int{0, 2, len(events)} {
		scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: events[:n]}, h.Observer)
		must(t, err)
		rr, err := scope.StartRun(ctx, as.RunOptions{ReplaySourceRunID: r.ID()})
		if n == 0 {
			if !errors.Is(err, as.ErrReplayIntegrity) {
				t.Fatal(err)
			}
			must(t, scope.Close())
			continue
		}
		must(t, err)
		_, _, err = rr.ModelCall(ctx, as.ModelRequest{Model: secret}, nil, opts)
		if !errors.Is(err, as.ErrReplayMismatch) {
			t.Fatal(err)
		}
		_, _, err = rr.ModelCall(ctx, as.ModelRequest{}, nil, opts)
		if n == 2 {
			if !errors.Is(err, as.ErrRecordingIntegrity) {
				t.Fatal(err)
			}
		} else {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			_, _, err = rr.ModelCall(ctx, as.ModelRequest{}, nil, opts)
			if !errors.Is(err, as.ErrReplayAlreadyConsumed) {
				t.Fatal(err)
			}
		}
		must(t, rr.Finish(ctx, success))
		must(t, scope.Close())
	}
	spans := h.Ended()
	if len(spans) != 4 || attr(spans[0], "stage") != "replay_lookup" || attr(spans[2], "outcome") != "timeout" {
		t.Fatal("unexpected replay spans")
	}
	if got := counters(h.metrics(t), "call.rejections", "reason"); got["mismatch"] != 2 || got["duplicate"] != 1 || got["incomplete"] != 1 {
		t.Fatal(got)
	}
}
