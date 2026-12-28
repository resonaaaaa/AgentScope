package application

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestHubBounded(t *testing.T) {
	var hub Hub
	ch, disconnect := hub.Subscribe("task")
	for range 10000 {
		if err := hub.Publish(t.Context(), d.OutboxEvent{TaskEvent: d.TaskEvent{TaskID: "task"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(ch) != 1 || cap(ch) != 1 {
		t.Fatal("unbounded notifications")
	}
	disconnect()
	if len(hub.listeners) != 0 {
		t.Fatal("subscription leak")
	}
}

type stubOutboxStore struct {
	batch      []d.OutboxEvent
	claimErr   error
	settleErr  error
	lagSeconds float64
	settled    atomic.Int64
}

func (s *stubOutboxStore) ClaimEvents(_ context.Context, _ int) ([]d.OutboxEvent, error) {
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	return s.batch, nil
}

func (s *stubOutboxStore) SettleEvent(ctx context.Context, e d.OutboxEvent, ok bool) error {
	_, _, err := s.SettleEventWithLag(ctx, e, ok)
	return err
}

func (s *stubOutboxStore) SettleEventWithLag(_ context.Context, _ d.OutboxEvent, ok bool) (float64, bool, error) {
	s.settled.Add(1)
	if s.settleErr != nil {
		return 0, false, s.settleErr
	}
	if !ok {
		return 0, false, nil
	}
	return s.lagSeconds, true, nil
}

type stubPublisher struct {
	err error
}

func (p stubPublisher) Publish(_ context.Context, _ d.OutboxEvent) error {
	return p.err
}

func TestDispatchMetricsCountOnlyAcknowledgedDelivery(t *testing.T) {
	reader := metric.NewManualReader()
	provider := metric.NewMeterProvider(metric.WithReader(reader))
	defer provider.Shutdown(context.Background())
	defer otel.SetMeterProvider(otel.GetMeterProvider())
	otel.SetMeterProvider(provider)

	store := &stubOutboxStore{batch: []d.OutboxEvent{{Attempts: 1}}, lagSeconds: 3}
	dispatcher := Dispatcher{Store: store, Publisher: stubPublisher{err: errors.New("publish failed")}}
	if _, err := dispatcher.Dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	dispatcher.Publisher = stubPublisher{}
	store.batch[0].Attempts++
	store.settleErr = errors.New("stale claim")
	if _, err := dispatcher.Dispatch(t.Context()); !errors.Is(err, store.settleErr) {
		t.Fatalf("expected stale settlement, got %v", err)
	}
	store.batch[0].Attempts++
	store.settleErr = nil
	if _, err := dispatcher.Dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			switch value := m.Data.(type) {
			case metricdata.Sum[int64]:
				for _, point := range value.DataPoints {
					counts[m.Name] += point.Value
				}
			case metricdata.Histogram[float64]:
				for _, point := range value.DataPoints {
					counts[m.Name] += int64(point.Count)
				}
			}
		}
	}
	for name, want := range map[string]int64{
		"failed": 2, "retries": 2, "delivered": 1, "delivery.duration": 3, "delivery.lag": 1,
	} {
		if got := counts["agentscope.outbox."+name]; got != want {
			t.Errorf("%s: got %d, want %d", name, got, want)
		}
	}
}

func TestDispatcherHealthProgressAndRetries(t *testing.T) {
	store := &stubOutboxStore{lagSeconds: 0.42}
	dsp := &Dispatcher{Store: store, Publisher: stubPublisher{}, Progress: NewDispatcherTracker()}

	// Before any poll
	st := dsp.Status(time.Now().UTC())
	if st.Status != "initializing" {
		t.Fatalf("expected initializing before start, got %+v", st)
	}

	// Empty batch poll marks healthy and updates timestamps
	n, err := dsp.Dispatch(t.Context())
	if err != nil || n != 0 {
		t.Fatalf("unexpected empty dispatch: n=%d err=%v", n, err)
	}
	st = dsp.Status(time.Now().UTC())
	if st.Status != "healthy" || st.LastPollCompletedAt == nil || st.LastSuccessAt == nil || st.ConsecutiveErrors != 0 {
		t.Fatalf("expected healthy after empty poll, got %+v", st)
	}

	// Retry batch (Attempts > 1) settles with lag
	store.batch = []d.OutboxEvent{
		{OutboxID: "o1", Attempts: 1, TaskEvent: d.TaskEvent{ID: "e1", TaskID: "t1"}},
		{OutboxID: "o2", Attempts: 2, TaskEvent: d.TaskEvent{ID: "e2", TaskID: "t2"}},
	}
	n, err = dsp.Dispatch(t.Context())
	if settled := store.settled.Load(); err != nil || n != 2 || settled != 2 {
		t.Fatalf("unexpected retry dispatch: n=%d err=%v settled=%d", n, err, settled)
	}

	// 3 consecutive claim errors -> degraded
	store.claimErr = errors.New("db hiccup")
	for range 3 {
		_, _ = dsp.Dispatch(t.Context())
	}
	st = dsp.Status(time.Now().UTC())
	if st.Status != "degraded" || st.ConsecutiveErrors != 3 {
		t.Fatalf("expected degraded after 3 consecutive errors, got %+v", st)
	}

	// Stalled when > 30s since last poll
	st = dsp.Status(time.Now().UTC().Add(35 * time.Second))
	if st.Status != "stalled" || st.ReasonCode != "poll_stalled" {
		t.Fatalf("expected stalled after 35s, got %+v", st)
	}
}
