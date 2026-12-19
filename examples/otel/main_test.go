package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	asotel "github.com/resonaaaaa/AgentScope/observability/otel"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestNativeAndEino(t *testing.T) {
	for _, agent := range []exchange{native, einoExchange} {
		rec := tracetest.NewSpanRecorder()
		tp := trace.NewTracerProvider(trace.WithSpanProcessor(rec))
		o, err := asotel.New(asotel.Config{TracerProvider: tp})
		if err != nil {
			t.Fatal(err)
		}
		if err := runModes(t.Context(), o, agent); err != nil {
			t.Fatal(err)
		}
		if err := tp.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
		spans := rec.Ended()
		if len(spans) != 9 {
			t.Fatalf("want 3 spans per mode, got %d", len(spans))
		}
		for i := 0; i < len(spans); i += 3 {
			model, tool, run := spans[i], spans[i+1], spans[i+2]
			if model.Name() != "agentscope.model" || tool.Name() != "agentscope.tool" || run.Name() != "agentscope.run" ||
				!model.Parent().Equal(run.SpanContext()) || !tool.Parent().Equal(run.SpanContext()) || len(tool.Links()) != 1 || !tool.Links()[0].SpanContext.Equal(model.SpanContext()) {
				t.Fatal("wrong span hierarchy or tool link")
			}
		}
	}
}

func TestOTLPHTTP(t *testing.T) {
	var traces, metrics atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || len(body) == 0 || r.Method != "POST" || r.Header.Get("Content-Type") != "application/x-protobuf" {
			t.Error("expected OTLP protobuf POST")
		}
		switch r.URL.Path {
		case "/v1/traces":
			traces.Add(1)
		case "/v1/metrics":
			metrics.Add(1)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer server.Close()
	for _, key := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_HEADERS", "OTEL_EXPORTER_OTLP_METRICS_HEADERS"} {
		t.Setenv(key, "")
	}
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", server.URL+"/v1/traces")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", server.URL+"/v1/metrics")
	if err := example(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if traces.Load()+metrics.Load() != 0 {
		t.Fatal("offline mode sent OTLP")
	}
	if err := example(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if traces.Load() == 0 || metrics.Load() == 0 {
		t.Fatal("missing export")
	}
}
