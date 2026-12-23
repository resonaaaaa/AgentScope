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
	h, err := otel.Meter(scope).Float64Histogram("agentscope."+name, metric.WithUnit("s"))
	if err == nil {
		h.Record(ctx, time.Since(start).Seconds())
	}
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
