package ports

import (
	"context"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type WorkerAttemptCursor struct {
	CreatedAt time.Time
	AttemptID string
}

type WorkerHeartbeatCursor struct {
	ReceivedAt time.Time
	SeqID      uint64
}

type HeartbeatRecord struct {
	SeqID  uint64
	Sample d.HeartbeatSample
}

// WorkerAdminStore provides isolated read queries and remote drain commands for operator management APIs.
type WorkerAdminStore interface {
	WorkerPoolSummary(ctx context.Context) (d.WorkerPoolSummary, error)
	ListWorkers(ctx context.Context, status d.WorkerStatus, agentType string, afterWorkerID string, limit int) (time.Time, []d.WorkerSummary, error)
	GetWorkerDetail(ctx context.Context, workerID string) (d.WorkerDetail, error)
	ListWorkerAttempts(ctx context.Context, workerID string, before *WorkerAttemptCursor, limit int) ([]d.AdminAttemptSummary, error)
	ListWorkerHeartbeats(ctx context.Context, workerID string, before *WorkerHeartbeatCursor, limit int, retention time.Duration) ([]HeartbeatRecord, error)
	DrainWorker(ctx context.Context, workerID, expectedRegistrationID string) (d.DrainResult, error)
}
