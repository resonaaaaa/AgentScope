package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestHealth(t *testing.T) {
	ready := false
	h := WithHealth(http.NotFoundHandler(), func(context.Context) error {
		if ready {
			return nil
		}
		return errors.New("offline")
	})
	for _, tc := range []struct {
		path string
		want int
	}{{"live", 200}, {"ready", 503}, {"ready", 200}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/health/"+tc.path, nil))
		if w.Code != tc.want {
			t.Fatal(w.Code)
		}
		if tc.want == 503 {
			ready = true
		}
	}
}

type streamStore struct {
	ports.Store
	reads int
}

func (s *streamStore) Get(context.Context, string, string) (d.Task, error) {
	return d.Task{Status: d.Running}, nil
}
func (s *streamStore) CheckOwner(context.Context, string, string) error { return nil }
func (s *streamStore) Events(ctx context.Context, owner, id string, after uint64, limit int) ([]d.TaskEvent, error) {
	s.reads++
	if limit != 64 {
		return nil, errors.New("unbounded page")
	}
	return []d.TaskEvent{{TaskID: id, ID: "id", Type: "TaskCreated", Sequence: 1}}, nil
}

type slowWriter struct {
	*httptest.ResponseRecorder
	deadline time.Time
	writes   int
}

func (w *slowWriter) SetWriteDeadline(v time.Time) error { w.deadline = v; return nil }
func (w *slowWriter) Write(b []byte) (int, error) {
	w.writes++
	if w.writes == 2 && w.deadline.After(time.Now()) {
		return 0, os.ErrDeadlineExceeded
	}
	if w.writes > 2 {
		return 0, errors.New("writer reused")
	}
	return w.ResponseRecorder.Write(b)
}

func TestBoundedStream(t *testing.T) {
	reader := metric.NewManualReader()
	provider := metric.NewMeterProvider(metric.WithReader(reader))
	defer provider.Shutdown(context.Background())
	defer otel.SetMeterProvider(otel.GetMeterProvider())
	otel.SetMeterProvider(provider)
	store := new(streamStore)
	h := New(application.New(store), map[string]string{"t": "owner"})
	req := httptest.NewRequest("GET", "/v1/tasks/id/events/stream", nil)
	req.Header.Set("Authorization", "Bearer t")
	w := &slowWriter{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(w, req)
	if w.writes != 2 || store.reads != 1 || !w.deadline.IsZero() {
		t.Fatal(w.writes, store.reads)
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if sum, ok := m.Data.(metricdata.Sum[int64]); ok {
				for _, point := range sum.DataPoints {
					counts[m.Name] += point.Value
				}
			}
		}
	}
	if counts["agentscope.sse.slow_consumers"] != 1 || counts["agentscope.sse.active"] != 0 ||
		counts["agentscope.sse.events"] != 0 || counts["agentscope.sse.backfilled"] != 0 {
		t.Fatalf("unexpected counts after write failure: %v", counts)
	}
}
