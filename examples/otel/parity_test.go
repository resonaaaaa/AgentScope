package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	asotel "github.com/resonaaaaa/AgentScope/observability/otel"
	"github.com/resonaaaaa/AgentScope/storage/memory"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdk "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type unavailable struct{ attempts int }

func (u *unavailable) ExportSpans(_ context.Context, spans []sdk.ReadOnlySpan) error {
	u.attempts += len(spans)
	return errors.New("synthetic exporter unavailable")
}
func (*unavailable) Shutdown(context.Context) error { return nil }

func TestObserverParity(t *testing.T) {
	for name, agent := range map[string]exchange{"native": native, "eino": einoExchange} {
		t.Run(name, func(t *testing.T) {
			var baseline []as.ExecutionEvent
			for _, mode := range []string{"off", "on", "unsampled", "unavailable"} {
				t.Run(mode, func(t *testing.T) {
					must := func(err error) {
						t.Helper()
						if err != nil {
							t.Fatal(err)
						}
					}
					rec := tracetest.NewSpanRecorder()
					backendFailure := new(unavailable)
					opts := []sdk.TracerProviderOption{sdk.WithSpanProcessor(rec)}
					if mode == "unsampled" {
						opts = append(opts, sdk.WithSampler(sdk.NeverSample()))
					}
					if mode == "unavailable" {
						opts = append(opts, sdk.WithSyncer(backendFailure))
					}
					tp := sdk.NewTracerProvider(opts...)
					reader := metric.NewManualReader()
					mp := metric.NewMeterProvider(metric.WithReader(reader))
					defer tp.Shutdown(t.Context())
					defer mp.Shutdown(t.Context())
					var o as.Observer
					if mode != "off" {
						var err error
						o, err = asotel.New(asotel.Config{TracerProvider: tp, MeterProvider: mp})
						must(err)
					}
					upstream := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled, Remote: true})
					ctx := trace.ContextWithSpanContext(t.Context(), upstream)
					db := memory.New()
					scope, err := as.NewScopeWithObserver(as.ScopeConfig{Mode: as.ModeRecord, Recorder: db}, o)
					must(err)
					const marker = "PRIVATE_MARKER"
					r, err := scope.StartRun(ctx, as.RunOptions{Metadata: map[string]json.RawMessage{marker: []byte("true")}})
					must(err)
					b := new(backend)
					must(agent(ctx, r, b))
					must(r.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded}))
					must(scope.Close())
					events, err := db.Snapshot(ctx, r.ID())
					must(err)
					if len(events) != 6 || b.count.Load() != 2 {
						t.Fatal("execution count")
					}
					ids := map[string]string{}
					for i := range events {
						e := &events[i]
						if e.CallID != "" {
							if ids[e.CallID] == "" {
								ids[e.CallID] = fmt.Sprintf("call-%d", i)
							}
							e.CallID = ids[e.CallID]
						}
						for id, key := range ids {
							e.Payload = bytes.ReplaceAll(e.Payload, []byte(id), []byte(key))
						}
						e.EventID = ""
						e.RunID = ""
						e.At = time.Time{}
					}
					if mode == "off" {
						baseline = events
						return
					}
					if !reflect.DeepEqual(baseline, events) {
						t.Fatal("recording changed")
					}
					spans := rec.Ended()
					if mode == "unsampled" {
						if len(spans) != 0 {
							t.Fatal("sampling")
						}
					} else if len(spans) != 3 || !spans[2].Parent().Equal(upstream) || len(spans[1].Links()) != 1 || !spans[1].Links()[0].SpanContext.Equal(spans[0].SpanContext()) {
						t.Fatal("span ancestry")
					}
					if mode == "unavailable" && backendFailure.attempts != 3 {
						t.Fatal("fault not exercised")
					}
					for _, s := range spans {
						if strings.Contains(fmt.Sprint(s.Name(), s.Attributes(), s.Status(), s.Events(), s.Links()), marker) {
							t.Fatal("marker in trace")
						}
					}
					var data metricdata.ResourceMetrics
					must(reader.Collect(ctx, &data))
					var calls, runs uint64
					for _, scope := range data.ScopeMetrics {
						for _, m := range scope.Metrics {
							if strings.Contains(fmt.Sprint(m), marker) {
								t.Fatal("marker in metrics")
							}
							if h, ok := m.Data.(metricdata.Histogram[float64]); ok {
								for _, d := range h.DataPoints {
									switch m.Name {
									case "agentscope.call.duration":
										calls += d.Count
									case "agentscope.run.duration":
										runs += d.Count
									}
								}
							}
						}
					}
					if calls != 2 || runs != 1 {
						t.Fatal("metric counts", calls, runs)
					}
				})
			}
		})
	}
}
