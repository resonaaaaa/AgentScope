package mysql

import (
	"bytes"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Receive real OTLP/HTTP exports from both worker processes and the server.
type collector struct {
	reject   atomic.Bool
	rejected chan struct{}
	mu       sync.Mutex
	spans    []*tracepb.Span
	metrics  map[string]bool
}

func newCollector(t *testing.T) (*collector, string) {
	c := &collector{rejected: make(chan struct{}, 1), metrics: map[string]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.reject.Load() {
			select {
			case c.rejected <- struct{}{}:
			default:
			}
			w.WriteHeader(400)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(400)
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		switch r.URL.Path {
		case "/v1/traces":
			var req traces.ExportTraceServiceRequest
			if err = proto.Unmarshal(raw, &req); err != nil {
				t.Error(err)
				return
			}
			for _, resource := range req.ResourceSpans {
				for _, scope := range resource.ScopeSpans {
					c.spans = append(c.spans, scope.Spans...)
				}
			}
		case "/v1/metrics":
			var req metrics.ExportMetricsServiceRequest
			if err = proto.Unmarshal(raw, &req); err != nil {
				t.Error(err)
				return
			}
			for _, resource := range req.ResourceMetrics {
				for _, scope := range resource.ScopeMetrics {
					for _, m := range scope.Metrics {
						c.metrics[m.Name] = true
					}
				}
			}
		default:
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(200)
	}))
	t.Cleanup(srv.Close)
	return c, srv.URL
}

func (c *collector) verify(t *testing.T, attempt, previous string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		seen := map[string]bool{}
		var linked, propagated, model, tool, server bool
		byID := map[string]*tracepb.Span{}
		for _, s := range c.spans {
			byID[string(s.SpanId)] = s
			seen[s.Name] = true
			if s.Name == "POST /v1/tasks" && hex.EncodeToString(s.TraceId) == "1234567890abcdef1234567890abcdef" {
				server = true
			}
			if s.Name != "agentscope.attempt" {
				continue
			}
			for _, attr := range s.Attributes {
				if attr.Key == "agentscope.attempt.id" && attr.Value.GetStringValue() == attempt && len(s.Links) == 2 {
					linked = hex.EncodeToString(s.Links[1].TraceId) == previous && !bytes.Equal(s.Links[0].TraceId, s.TraceId) && !bytes.Equal(s.Links[1].TraceId, s.TraceId)
				}
			}
		}
		for _, s := range c.spans {
			p := byID[string(s.ParentSpanId)]
			if p == nil || !bytes.Equal(p.TraceId, s.TraceId) {
				continue
			}
			if s.Name == "POST /v1/worker/attempts/{id}/start" && p.Name == "agentscope.attempt" {
				propagated = true
			}
			if p.Name == "agentscope.run" {
				if grand := byID[string(p.ParentSpanId)]; grand != nil && grand.Name == "agentscope.attempt" {
					if s.Name == "agentscope.model" {
						model = true
					}
					if s.Name == "agentscope.tool" {
						tool = true
					}
				}
			}
		}
		ok := server && linked && propagated && model && tool && c.metrics["agentscope.outbox.delivered"] && c.metrics["agentscope.outbox.pending"] && c.metrics["agentscope.sse.events"] && c.metrics["agentscope.checkpoints.created"] && c.metrics["agentscope.tasks.created"] && c.metrics["agentscope.worker.executing"] && c.metrics["agentscope.attempt.duration"]
		if !ok && time.Until(deadline) < 250*time.Millisecond {
			t.Log(server, linked, propagated, model, tool, seen, c.metrics)
		}
		c.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("missing distributed telemetry")
}
