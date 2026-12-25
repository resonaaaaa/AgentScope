package ports

import (
	"context"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

// ObservabilityStore provides read-only database health checks and short consistent snapshots.
type ObservabilityStore interface {
	CheckMySQLHealth(ctx context.Context) d.ComponentHealth
	GetObservabilitySnapshot(ctx context.Context) (d.ObservabilitySnapshot, error)
}

// MetricsQueryReader provides bounded, fixed-rule time-series queries against an optional metrics backend.
type MetricsQueryReader interface {
	CheckMetricsHealth(ctx context.Context) d.ComponentHealth
	QueryMetrics(ctx context.Context, group string, spec d.MetricsWindowSpec, end time.Time) (d.MetricsResponse, error)
}
