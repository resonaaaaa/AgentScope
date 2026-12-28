package mysql

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// ObserveBacklog registers one callback per Runtime process. The gauges describe
// shared database state, so replicas should be aggregated with max, not sum.
func (s *Store) ObserveBacklog() (metric.Registration, error) {
	m := otel.Meter("agentscope.runtime")
	tasks, err := m.Int64ObservableGauge("agentscope.tasks.pending")
	if err != nil {
		return nil, err
	}
	pending, err := m.Int64ObservableGauge("agentscope.outbox.pending")
	if err != nil {
		return nil, err
	}
	age, err := m.Float64ObservableGauge("agentscope.outbox.oldest_pending_age", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	// Export the source clock as the value. A Collector can keep serving the
	// previous sample with a new Prometheus scrape timestamp after OTLP stops.
	sampled, err := m.Int64ObservableGauge("agentscope.backlog.sampled_unix_seconds")
	if err != nil {
		return nil, err
	}
	return m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		var n, p int64
		var seconds float64
		err := s.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM tasks WHERE status='pending'),COUNT(*),
 COALESCE(TIMESTAMPDIFF(MICROSECOND,MIN(created_at),UTC_TIMESTAMP(6))/1000000,0)
 FROM outbox_events WHERE status<>'delivered'`).Scan(&n, &p, &seconds)
		if err != nil {
			return err
		}
		o.ObserveInt64(tasks, n)
		o.ObserveInt64(pending, p)
		o.ObserveFloat64(age, max(seconds, 0))
		o.ObserveInt64(sampled, time.Now().Unix())
		return nil
	}, tasks, pending, age, sampled)
}
