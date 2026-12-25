package application

import (
	"context"
	"time"

	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

type ObservabilityService struct {
	store      ports.ObservabilityStore
	metrics    ports.MetricsQueryReader
	dispatcher *Dispatcher
	readyCheck func(context.Context) error
}

func NewObservabilityService(
	store ports.ObservabilityStore,
	metrics ports.MetricsQueryReader,
	dispatcher *Dispatcher,
	readyCheck func(context.Context) error,
) *ObservabilityService {
	return &ObservabilityService{
		store:      store,
		metrics:    metrics,
		dispatcher: dispatcher,
		readyCheck: readyCheck,
	}
}

func (s *ObservabilityService) Health(ctx context.Context) d.ObservabilityHealth {
	now := time.Now().UTC().Truncate(time.Microsecond)
	components := map[string]d.ComponentHealth{
		"runtime_live": {Status: "healthy", CheckedAt: now},
	}

	// Readiness probe summary
	if s.readyCheck != nil {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := s.readyCheck(rctx)
		cancel()
		if err != nil {
			components["runtime_ready"] = d.ComponentHealth{
				Status:     "unhealthy",
				CheckedAt:  now,
				ReasonCode: "not_ready",
			}
		} else {
			components["runtime_ready"] = d.ComponentHealth{Status: "healthy", CheckedAt: now}
		}
	}

	// MySQL component check
	mysqlHealth := d.ComponentHealth{Status: "unhealthy", CheckedAt: now, ReasonCode: "store_unconfigured"}
	if s.store != nil {
		mysqlHealth = s.store.CheckMySQLHealth(ctx)
	}
	components["mysql"] = mysqlHealth

	// Dispatcher progress (instance-local)
	disp := d.DispatcherProgress{Status: "initializing", ReasonCode: "not_started"}
	if s.dispatcher != nil {
		disp = s.dispatcher.Status(now)
	}
	components["dispatcher"] = d.ComponentHealth{
		Status:     disp.Status,
		CheckedAt:  now,
		ReasonCode: disp.ReasonCode,
	}

	// Worker pool health (independent snapshot; full capacity != unhealthy)
	if s.store != nil {
		snap, err := s.store.GetObservabilitySnapshot(ctx)
		if err != nil {
			components["worker_pool"] = d.ComponentHealth{
				Status:     "degraded",
				CheckedAt:  now,
				ReasonCode: "snapshot_unavailable",
			}
		} else if snap.WorkerPool.ActiveWorkers > 0 {
			components["worker_pool"] = d.ComponentHealth{Status: "healthy", CheckedAt: now}
		} else if snap.WorkerPool.DrainingWorkers > 0 {
			components["worker_pool"] = d.ComponentHealth{Status: "degraded", CheckedAt: now, ReasonCode: "all_workers_draining"}
		} else {
			components["worker_pool"] = d.ComponentHealth{Status: "degraded", CheckedAt: now, ReasonCode: "no_active_workers"}
		}
	}

	// Metrics backend health (optional; never impacts runtime readiness)
	if s.metrics == nil {
		components["metrics"] = d.ComponentHealth{
			Status:     "not_configured",
			CheckedAt:  now,
			ReasonCode: "metrics_not_configured",
		}
	} else {
		components["metrics"] = s.metrics.CheckMetricsHealth(ctx)
	}

	return d.ObservabilityHealth{
		ObservedAt:    now,
		InstanceID:    telemetry.InstanceID(),
		DeploymentEnv: telemetry.DeploymentEnv(),
		Components:    components,
		Dispatcher:    disp,
	}
}

func (s *ObservabilityService) Snapshot(ctx context.Context) (d.ObservabilitySnapshot, error) {
	if s.store == nil {
		return d.ObservabilitySnapshot{}, d.ErrStorageUnavailable
	}
	snap, err := s.store.GetObservabilitySnapshot(ctx)
	if err != nil {
		return d.ObservabilitySnapshot{}, err
	}
	snap.DeploymentEnv = telemetry.DeploymentEnv()
	if snap.Scope == "" {
		snap.Scope = "deployment"
	}
	return snap, nil
}

func (s *ObservabilityService) Metrics(ctx context.Context, group, window string) (d.MetricsResponse, error) {
	if !d.ValidMetricsGroup(group) {
		return d.MetricsResponse{}, d.ErrInvalidRequest
	}
	spec, ok := d.ParseMetricsWindow(window)
	if !ok {
		return d.MetricsResponse{}, d.ErrInvalidRequest
	}
	if s.metrics == nil {
		return d.MetricsResponse{}, d.ErrMetricsNotConfigured
	}
	res, err := s.metrics.QueryMetrics(ctx, group, spec, time.Now().UTC())
	if err != nil {
		return d.MetricsResponse{}, err
	}
	res.DeploymentEnv = telemetry.DeploymentEnv()
	return res, nil
}
