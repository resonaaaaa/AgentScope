package asotel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/storage/memory"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

const secret = "PRIVATE_TEST_MARKER"

var success = as.RunOutcome{Status: as.RunStatusSucceeded}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type harness struct {
	as.Observer
	*tracetest.SpanRecorder
	reader *sdkmetric.ManualReader
	tp     *sdktrace.TracerProvider
	mp     *sdkmetric.MeterProvider
}

func setup(t *testing.T, sampler sdktrace.Sampler) *harness {
	t.Helper()
	rec := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec), sdktrace.WithSampler(sampler))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { must(t, tp.Shutdown(context.Background())); must(t, mp.Shutdown(context.Background())) })
	o, err := New(Config{TracerProvider: tp, MeterProvider: mp})
	must(t, err)
	return &harness{o, rec, reader, tp, mp}
}

func attr(s sdktrace.ReadOnlySpan, key string) string {
	for _, v := range s.Attributes() {
		if string(v.Key) == "agentscope."+key {
			return v.Value.Emit()
		}
	}
	return ""
}
func (h *harness) metrics(t *testing.T) map[string]metricdata.Aggregation {
	t.Helper()
	var rm metricdata.ResourceMetrics
	must(t, h.reader.Collect(t.Context(), &rm))
	m := map[string]metricdata.Aggregation{}
	for _, scope := range rm.ScopeMetrics {
		for _, v := range scope.Metrics {
			if strings.Contains(fmt.Sprint(v), secret) {
				t.Fatal("private metric data")
			}
			m[strings.TrimPrefix(v.Name, "agentscope.")] = v.Data
		}
	}
	return m
}
func counters(m map[string]metricdata.Aggregation, name, key string) map[string]int64 {
	result := map[string]int64{}
	if m[name] == nil {
		return result
	}
	for _, d := range m[name].(metricdata.Sum[int64]).DataPoints {
		v, _ := d.Attributes.Value(attribute.Key("agentscope." + key))
		result[v.Emit()] += d.Value
	}
	return result
}

type frames struct {
	chunks   []as.Chunk
	closeErr error
}

func (f *frames) Recv() (as.Chunk, error) {
	if len(f.chunks) == 0 {
		return as.Chunk{}, io.EOF
	}
	c := f.chunks[0]
	f.chunks = f.chunks[1:]
	return c, nil
}
func (f *frames) Close() error { return f.closeErr }
func (f *frames) GenerateStream(context.Context, as.ModelRequest) (as.ModelStream, error) {
	return f, nil
}

func TestThreeModesAndConcurrentLinks(t *testing.T) {
	h := setup(t, sdktrace.AlwaysSample())
	ctx := t.Context()
	db := memory.New()
	var source string
	var invoked atomic.Int32
	for _, mode := range []as.Mode{as.ModeLive, as.ModeRecord, as.ModeReplay} {
		cfg := as.ScopeConfig{Mode: mode, Recorder: db, SnapshotReader: db}
		scope, err := as.NewScopeWithObserver(cfg, h.Observer)
		must(t, err)
		before := len(h.Ended())
		r, err := scope.StartRun(ctx, as.RunOptions{ReplaySourceRunID: source, Metadata: map[string]json.RawMessage{secret: []byte("true")}})
		must(t, err)
		if mode == as.ModeRecord {
			source = r.ID()
		}
		if mode == as.ModeReplay && r.ID() == source {
			t.Fatal("reused recording identity")
		}
		invoked.Store(0)
		provider := as.StreamingModelFunc(func(ctx context.Context, _ as.ModelRequest) (as.ModelStream, error) {
			invoked.Add(1)
			if !trace.SpanContextFromContext(ctx).IsValid() {
				t.Error("no streaming context")
			}
			return &frames{chunks: []as.Chunk{{}, {Delta: as.ChunkDelta{Content: secret, ToolCalls: []as.ToolCallDelta{
				{Index: 0, ID: secret + "a", Name: secret, ArgumentsDelta: "{\"" + secret + "\":1}"},
				{Index: 1, ID: secret + "b", Name: secret, ArgumentsDelta: "{}"},
			}}}, {Usage: &as.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}}}}, nil
		})
		req := as.ModelRequest{Model: secret}
		st, ref, err := r.StreamModelCall(ctx, req, provider, as.ModelCallOptions{InvocationKey: secret})
		must(t, err)
		for {
			_, err = st.Recv()
			if err == io.EOF {
				break
			}
			must(t, err)
		}
		resp, err := st.Result()
		must(t, err)
		must(t, st.Close())
		if len(resp.Message.ToolCalls) != 2 {
			t.Fatal("tool declarations missing")
		}
		var wg sync.WaitGroup
		var running atomic.Int32
		both := make(chan struct{})

		executor := as.ToolExecutorFunc(func(ctx context.Context, _ as.ToolCallRequest) (as.ToolResult, error) {
			invoked.Add(1)
			if running.Add(1) == 2 {
				close(both)
			}
			select {
			case <-both:
			case <-time.After(3 * time.Second):
				return as.ToolResult{}, errors.New("tools did not overlap")
			}
			if !trace.SpanContextFromContext(ctx).IsValid() {
				t.Error("no tool context")
			}

			return as.ToolResult{Output: json.RawMessage("\"" + secret + "\"")}, nil
		})
		for _, decl := range resp.Message.ToolCalls {
			wg.Go(func() {
				if _, err := r.ExecuteTool(ctx, ref, decl, executor); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		_, _, err = r.ModelCall(ctx, req, as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
			invoked.Add(1)
			return as.ModelResponse{}, nil
		}), as.ModelCallOptions{InvocationKey: "final"})
		must(t, err)
		must(t, r.Finish(ctx, success))
		must(t, scope.Close())
		if mode == as.ModeReplay && invoked.Load() != 0 || mode != as.ModeReplay && invoked.Load() != 4 {
			t.Fatalf("%s executions %d", mode, invoked.Load())
		}
		spans := h.Ended()[before:]
		if len(spans) != 5 || spans[4].Name() != "agentscope.run" || spans[0].Name() != "agentscope.model" || attr(spans[0], "call.id") != ref.ID() || attr(spans[0], "model.chunks") != "3" || spans[3].Name() != "agentscope.model" {
			t.Fatal("unexpected SDK tree", len(spans))
		}
		for i, s := range spans {
			if s.SpanKind() != trace.SpanKindInternal || attr(s, "run.id") != r.ID() || attr(s, "mode") != string(mode) || s.Status().Code != codes.Unset || strings.Contains(fmt.Sprint(s.Name(), s.Attributes(), s.Status(), s.Events(), s.Links()), secret) {
				t.Fatal("span metadata", s.Name())
			}
			if i < 4 && !s.Parent().Equal(spans[4].SpanContext()) {
				t.Fatal("wrong parent")
			}
			if i == 1 || i == 2 {
				if s.Name() != "agentscope.tool" || len(s.Links()) != 1 || !s.Links()[0].SpanContext.Equal(spans[0].SpanContext()) {
					t.Fatal("wrong source")
				}
			}
		}
	}
	m := h.metrics(t)
	tokens := counters(m, "model.tokens", "token.type")
	if tokens["prompt"] != 6 || tokens["completion"] != 4 || len(tokens) != 2 {
		t.Fatal(tokens)
	}
	for _, d := range m["model.tokens"].(metricdata.Sum[int64]).DataPoints {
		if v, _ := d.Attributes.Value("agentscope.mode"); v.Emit() == "replay" || d.Attributes.Len() != 2 {
			t.Fatal("unbounded tokens or replay")
		}
	}
}

func TestIsolationLateChildAndSignalSelection(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("empty config")
	}
	a, b := setup(t, sdktrace.AlwaysSample()), setup(t, sdktrace.AlwaysSample())
	ctx, parent := a.tp.Tracer("upstream").Start(t.Context(), "parent")
	now := time.Now()
	r := b.StartRun(ctx, as.RunInfo{RunID: "b", Mode: as.ModeLive, StartedAt: now})
	_, child := r.StartCall(ctx, as.CallInfo{Kind: as.CallModel, StartedAt: now})
	end := time.Now()
	r.End(as.RunSummary{Status: as.RunStatusSucceeded, EndedAt: time.Now()})
	child.End(as.CallSummary{Outcome: as.CallSucceeded, EndedAt: end})
	spans := b.Ended()
	if len(spans) != 2 || !spans[0].Parent().Equal(parent.SpanContext()) || !spans[1].Parent().Equal(spans[0].SpanContext()) || !spans[1].EndTime().Equal(end) || len(a.Ended()) != 0 {
		t.Fatal("late child or isolation")
	}
	only, err := New(Config{MeterProvider: a.mp})
	must(t, err)
	ro := only.StartRun(ctx, as.RunInfo{StartedAt: now, Mode: as.ModeLive})
	c, co := ro.StartCall(ctx, as.CallInfo{Kind: as.CallModel, StartedAt: now})
	co.End(as.CallSummary{Outcome: as.CallSucceeded, EndedAt: end})
	ro.End(as.RunSummary{Status: as.RunStatusSucceeded, EndedAt: end})
	if c != ctx || len(a.Ended()) != 0 || !parent.IsRecording() || a.metrics(t)["call.duration"] == nil {
		t.Fatal("metrics-only changed trace")
	}
	parent.End()
	only, err = New(Config{TracerProvider: b.tp})
	must(t, err)
	only.StartRun(t.Context(), as.RunInfo{StartedAt: now}).End(as.RunSummary{EndedAt: end})
	if len(b.Ended()) != 3 || len(a.Ended()) != 1 {
		t.Fatal("trace-only isolation")
	}
}

func TestUpstreamAndHTTP(t *testing.T) {
	h := setup(t, sdktrace.AlwaysSample())
	prop := propagation.TraceContext{}
	incoming := http.Header{}
	incoming.Set("traceparent", "00-12345678901234567890123456789012-1234567890123456-01")
	incoming.Set("tracestate", "vendor=ok")
	in := prop.Extract(t.Context(), propagation.HeaderCarrier(incoming))
	scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeLive}, h.Observer)
	must(t, err)
	r, err := scope.StartRun(in, as.RunOptions{})
	must(t, err)
	got := make(chan trace.SpanContext, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Baggage") != "" || req.Header.Get("Authorization") != "" || req.Header.Get("Tracestate") != "vendor=ok" || strings.Contains(fmt.Sprint(req.Header), r.ID()) {
			t.Error("unexpected headers")
		}
		got <- trace.SpanContextFromContext(prop.Extract(req.Context(), propagation.HeaderCarrier(req.Header)))
	}))
	defer server.Close()
	type key struct{}
	caller, cancel := context.WithTimeout(context.WithValue(t.Context(), key{}, secret), 10*time.Second)
	defer cancel()
	_, _, err = r.ModelCall(caller, as.ModelRequest{}, as.ModelExecutorFunc(func(ctx context.Context, _ as.ModelRequest) (as.ModelResponse, error) {
		d, _ := ctx.Deadline()
		want, _ := caller.Deadline()
		if ctx.Value(key{}) != secret || !d.Equal(want) {
			t.Error("lost caller context")
		}
		req, err := http.NewRequestWithContext(ctx, "GET", server.URL, nil)
		if err != nil {
			return as.ModelResponse{}, err
		}
		prop.Inject(ctx, propagation.HeaderCarrier(req.Header))
		res, err := server.Client().Do(req)
		if err != nil {
			return as.ModelResponse{}, err
		}
		return as.ModelResponse{}, res.Body.Close()
	}), as.ModelCallOptions{})
	must(t, err)
	must(t, r.Finish(caller, success))
	must(t, scope.Close())
	s := h.Ended()
	if !s[1].Parent().Equal(trace.SpanContextFromContext(in)) || !s[0].Parent().Equal(s[1].SpanContext()) || !(<-got).Equal(s[0].SpanContext().WithRemote(true)) {
		t.Fatal("propagation mismatch")
	}
}

func TestConcurrentRuns(t *testing.T) {
	h := setup(t, sdktrace.AlwaysSample())
	s, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeLive}, h.Observer)
	must(t, err)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			ctx := t.Context()
			r, err := s.StartRun(ctx, as.RunOptions{})
			if err != nil {
				t.Error(err)
				return
			}
			_, err = r.ExecuteToolDirect(ctx, "k", as.ToolCallRequest{Name: secret, Arguments: []byte("{}")}, as.ToolExecutorFunc(func(context.Context, as.ToolCallRequest) (as.ToolResult, error) { return as.ToolResult{}, nil }))
			if err := errors.Join(err, r.Finish(ctx, success)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	must(t, s.Close())
	ids := map[string]trace.SpanContext{}
	for _, span := range h.Ended() {
		if span.Name() == "agentscope.run" {
			ids[attr(span, "run.id")] = span.SpanContext()
		}
	}
	if len(ids) != 16 || len(h.Ended()) != 32 {
		t.Fatal("missing spans")
	}
	for _, span := range h.Ended() {
		if span.Name() == "agentscope.tool" && (len(span.Links()) != 0 || !span.Parent().Equal(ids[attr(span, "run.id")])) {
			t.Fatal("cross-run link")
		}
	}
}
