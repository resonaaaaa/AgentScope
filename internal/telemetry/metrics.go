package telemetry

import (
	"context"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
	"time"
)

const scope = "agentscope.runtime"

// Only bounded instrument names are used. Business identifiers belong on spans.
func Add(ctx context.Context, name string, n int64) {
	c, err := otel.Meter(scope).Int64Counter("agentscope." + name)
	if err == nil {
		c.Add(ctx, n)
	}
}

func Active(ctx context.Context, name string, delta int64) {
	c, err := otel.Meter(scope).Int64UpDownCounter("agentscope." + name)
	if err == nil {
		c.Add(ctx, delta)
	}
}

func Duration(ctx context.Context, name string, start time.Time) {
	RecordFloat(ctx, name, time.Since(start).Seconds())
}

// RecordFloat records a non-negative duration or lag observation in seconds.
func RecordFloat(ctx context.Context, name string, seconds float64) {
	if seconds < 0 {
		seconds = 0
	}
	h, err := otel.Meter(scope).Float64Histogram("agentscope."+name, metric.WithUnit("s"))
	if err == nil {
		h.Record(ctx, seconds)
	}
}

// InitRuntimeCounters pre-registers and initializes known monotonic counters and
// gauges to 0 at startup so Prometheus queries do not lose series before the first failure/cancel.
func InitRuntimeCounters(ctx context.Context) {
	for _, name := range []string{
		"tasks.created",
		"tasks.completed",
		"tasks.failed",
		"tasks.cancelled",
		"scheduler.claims",
		"scheduler.lease_lost",
		"checkpoints.created",
		"outbox.delivered",
		"outbox.failed",
		"outbox.retries",
		"sse.events",
		"sse.backfilled",
		"sse.reconnects",
		"sse.slow_consumers",
	} {
		Add(ctx, name, 0)
	}
	Active(ctx, "sse.active", 0)
}

// InitWorkerCounters pre-registers worker gauges to 0 at startup.
func InitWorkerCounters(ctx context.Context) {
	Active(ctx, "worker.active", 0)
	Active(ctx, "worker.executing", 0)
}

func Committed(ctx context.Context, kind string) {
	var name string
	switch kind {
	case "TaskCreated":
		name = "tasks.created"
	case "TaskSucceeded":
		name = "tasks.completed"
	case "TaskFailed":
		name = "tasks.failed"
	case "TaskCancelled":
		name = "tasks.cancelled"
	case "AttemptLeased":
		name = "scheduler.claims"
	case "AttemptLost":
		name = "scheduler.lease_lost"
	case "CheckpointCreated":
		name = "checkpoints.created"
	default:
		return
	}
	Add(ctx, name, 1)
}
