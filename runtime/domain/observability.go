package domain

import (
	"errors"
	"time"
)

var (
	ErrMetricsUnavailable   = errors.New("metrics_unavailable")
	ErrMetricsNotConfigured = errors.New("metrics_not_configured")
)

const (
	MetricsGroupTasks    = "tasks"
	MetricsGroupAttempts = "attempts"
	MetricsGroupWorkers  = "workers"
	MetricsGroupOutbox   = "outbox"
	MetricsGroupSSE      = "sse"
)

func ValidMetricsGroup(group string) bool {
	switch group {
	case MetricsGroupTasks, MetricsGroupAttempts, MetricsGroupWorkers, MetricsGroupOutbox, MetricsGroupSSE:
		return true
	}
	return false
}

// MetricsWindowSpec defines the fixed duration and chart step for an allowed window parameter.
type MetricsWindowSpec struct {
	Window      string
	Duration    time.Duration
	StepSeconds int64
}

func ParseMetricsWindow(window string) (MetricsWindowSpec, bool) {
	if window == "" {
		window = "15m"
	}
	switch window {
	case "15m":
		return MetricsWindowSpec{Window: "15m", Duration: 15 * time.Minute, StepSeconds: 15}, true
	case "1h":
		return MetricsWindowSpec{Window: "1h", Duration: time.Hour, StepSeconds: 30}, true
	case "6h":
		return MetricsWindowSpec{Window: "6h", Duration: 6 * time.Hour, StepSeconds: 120}, true
	case "24h":
		return MetricsWindowSpec{Window: "24h", Duration: 24 * time.Hour, StepSeconds: 300}, true
	default:
		return MetricsWindowSpec{}, false
	}
}

type ComponentHealth struct {
	Status     string    `json:"status"`
	CheckedAt  time.Time `json:"checked_at"`
	ReasonCode string    `json:"reason_code,omitempty"`
}

type DispatcherProgress struct {
	Status              string     `json:"status"`
	StartedAt           *time.Time `json:"started_at,omitempty"`
	LastPollCompletedAt *time.Time `json:"last_poll_completed_at,omitempty"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	ConsecutiveErrors   int        `json:"consecutive_errors"`
	LastBatchSize       int        `json:"last_batch_size"`
	ReasonCode          string     `json:"reason_code,omitempty"`
}

type ObservabilityHealth struct {
	ObservedAt    time.Time                  `json:"observed_at"`
	InstanceID    string                     `json:"instance_id"`
	DeploymentEnv string                     `json:"deployment_env"`
	Components    map[string]ComponentHealth `json:"components"`
	Dispatcher    DispatcherProgress         `json:"dispatcher"`
}

type WorkerPoolCapacitySnapshot struct {
	Available         bool     `json:"available"`
	ReasonCode        string   `json:"reason_code,omitempty"`
	ActiveWorkers     int      `json:"active_workers"`
	DrainingWorkers   int      `json:"draining_workers"`
	UnavailableWorkers int     `json:"unavailable_workers"`
	TotalSlots        int      `json:"total_slots"`
	UsedSlots         int      `json:"used_slots"`
	Utilization       *float64 `json:"utilization,omitempty"`
}

type OutboxBacklogSnapshot struct {
	Available               bool     `json:"available"`
	ReasonCode              string   `json:"reason_code,omitempty"`
	Pending                 int64    `json:"pending"`
	Claimed                 int64    `json:"claimed"`
	Failed                  int64    `json:"failed"`
	UndeliveredTotal        int64    `json:"undelivered_total"`
	OldestPendingAgeSeconds *float64 `json:"oldest_pending_age_seconds,omitempty"`
}

type ObservabilitySnapshot struct {
	ObservedAt    time.Time                  `json:"observed_at"`
	DeploymentEnv string                     `json:"deployment_env"`
	Scope         string                     `json:"scope"`
	WorkerPool    WorkerPoolCapacitySnapshot `json:"worker_pool"`
	Outbox        OutboxBacklogSnapshot      `json:"outbox"`
}

type MetricPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Value     *float64  `json:"value"`
}

type MetricSeries struct {
	Name       string        `json:"name"`
	Unit       string        `json:"unit"`
	Status     string        `json:"status"`
	ReasonCode string        `json:"reason_code,omitempty"`
	SampledAt  *time.Time    `json:"sampled_at,omitempty"`
	Points     []MetricPoint `json:"points"`
}

type MetricsResponse struct {
	Group         string         `json:"group"`
	Window        string         `json:"window"`
	DeploymentEnv string         `json:"deployment_env"`
	Start         time.Time      `json:"start"`
	End           time.Time      `json:"end"`
	StepSeconds   int64          `json:"step_seconds"`
	Series        []MetricSeries `json:"series"`
}
