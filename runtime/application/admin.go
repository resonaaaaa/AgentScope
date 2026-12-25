package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

const DefaultHeartbeatRetention = 24 * time.Hour

type WorkerAdminService struct {
	store               ports.WorkerAdminStore
	retention           time.Duration
	collectionStartedAt time.Time
}

func NewWorkerAdmin(store ports.WorkerAdminStore, retention time.Duration, collectionStartedAt time.Time) *WorkerAdminService {
	if retention <= 0 {
		retention = DefaultHeartbeatRetention
	}
	if collectionStartedAt.IsZero() {
		collectionStartedAt = time.Now().UTC().Truncate(time.Microsecond)
	}
	return &WorkerAdminService{
		store:               store,
		retention:           retention,
		collectionStartedAt: collectionStartedAt.UTC().Truncate(time.Microsecond),
	}
}

type WorkerListPage struct {
	ObservedAt time.Time         `json:"observed_at"`
	Workers    []d.WorkerSummary `json:"workers"`
	Next       string            `json:"next_cursor,omitempty"`
}

type WorkerAttemptsPage struct {
	Attempts []d.AdminAttemptSummary `json:"attempts"`
	Next     string                  `json:"next_cursor,omitempty"`
}

type WorkerHeartbeatsPage struct {
	Heartbeats          []d.HeartbeatSample `json:"heartbeats"`
	Next                string              `json:"next_cursor,omitempty"`
	RetentionSeconds    int64               `json:"retention_seconds"`
	CollectionStartedAt time.Time           `json:"collection_started_at"`
}

type workerListCursor struct {
	Kind      string `json:"k"`
	Status    string `json:"s,omitempty"`
	AgentType string `json:"a,omitempty"`
	WorkerID  string `json:"w"`
}

type workerAttemptCursor struct {
	Kind      string    `json:"k"`
	WorkerID  string    `json:"w"`
	CreatedAt time.Time `json:"c"`
	AttemptID string    `json:"a"`
}

type workerHeartbeatCursor struct {
	Kind       string    `json:"k"`
	WorkerID   string    `json:"w"`
	ReceivedAt time.Time `json:"r"`
	SeqID      uint64    `json:"i"`
}

func encodeOpaqueCursor(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeOpaqueCursor(raw string, dst any) error {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return d.ErrInvalidRequest
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return d.ErrInvalidRequest
	}
	return nil
}

func (s *WorkerAdminService) Summary(ctx context.Context, op d.Operator) (d.WorkerPoolSummary, error) {
	summary, err := s.store.WorkerPoolSummary(ctx)
	if err != nil {
		return d.WorkerPoolSummary{}, err
	}
	summary.Permissions = slices.Clone(op.Permissions)
	if summary.Permissions == nil {
		summary.Permissions = []string{}
	}
	return summary, nil
}

func (s *WorkerAdminService) ListWorkers(ctx context.Context, status d.WorkerStatus, agentType, cursor string, limit int) (WorkerListPage, error) {
	if limit < 1 || limit > 100 {
		return WorkerListPage{}, d.ErrInvalidRequest
	}
	if status != "" && !status.Valid() {
		return WorkerListPage{}, d.ErrInvalidRequest
	}
	if agentType != "" && !valid(agentType, 128) {
		return WorkerListPage{}, d.ErrInvalidRequest
	}
	var afterID string
	if cursor != "" {
		var c workerListCursor
		if err := decodeOpaqueCursor(cursor, &c); err != nil || c.Kind != "workers" || c.Status != string(status) || c.AgentType != agentType || !valid(c.WorkerID, 64) {
			return WorkerListPage{}, d.ErrInvalidRequest
		}
		afterID = c.WorkerID
	}
	observedAt, workers, err := s.store.ListWorkers(ctx, status, agentType, afterID, limit+1)
	if err != nil {
		return WorkerListPage{}, err
	}
	if workers == nil {
		workers = []d.WorkerSummary{}
	}
	for i := range workers {
		if workers[i].Capabilities == nil {
			workers[i].Capabilities = []d.WorkerCapability{}
		}
	}
	page := WorkerListPage{ObservedAt: observedAt, Workers: workers}
	if len(workers) > limit {
		last := workers[limit-1]
		page.Workers = workers[:limit]
		next, err := encodeOpaqueCursor(workerListCursor{
			Kind:      "workers",
			Status:    string(status),
			AgentType: agentType,
			WorkerID:  last.WorkerID,
		})
		if err != nil {
			return WorkerListPage{}, err
		}
		page.Next = next
	}
	return page, nil
}

func (s *WorkerAdminService) GetWorker(ctx context.Context, workerID string) (d.WorkerDetail, error) {
	if !valid(workerID, 64) {
		return d.WorkerDetail{}, d.ErrInvalidRequest
	}
	detail, err := s.store.GetWorkerDetail(ctx, workerID)
	if err != nil {
		return d.WorkerDetail{}, err
	}
	if detail.Worker.Capabilities == nil {
		detail.Worker.Capabilities = []d.WorkerCapability{}
	}
	if detail.Leases == nil {
		detail.Leases = []d.AdminLeaseSummary{}
	}
	return detail, nil
}

func (s *WorkerAdminService) ListAttempts(ctx context.Context, workerID, cursor string, limit int) (WorkerAttemptsPage, error) {
	if !valid(workerID, 64) || limit < 1 || limit > 100 {
		return WorkerAttemptsPage{}, d.ErrInvalidRequest
	}
	var before *ports.WorkerAttemptCursor
	if cursor != "" {
		var c workerAttemptCursor
		if err := decodeOpaqueCursor(cursor, &c); err != nil || c.Kind != "worker_attempts" || c.WorkerID != workerID || c.CreatedAt.IsZero() || len(c.AttemptID) != 36 {
			return WorkerAttemptsPage{}, d.ErrInvalidRequest
		}
		before = &ports.WorkerAttemptCursor{CreatedAt: c.CreatedAt.UTC(), AttemptID: c.AttemptID}
	}
	attempts, err := s.store.ListWorkerAttempts(ctx, workerID, before, limit+1)
	if err != nil {
		return WorkerAttemptsPage{}, err
	}
	if attempts == nil {
		attempts = []d.AdminAttemptSummary{}
	}
	page := WorkerAttemptsPage{Attempts: attempts}
	if len(attempts) > limit {
		last := attempts[limit-1]
		page.Attempts = attempts[:limit]
		next, err := encodeOpaqueCursor(workerAttemptCursor{
			Kind:      "worker_attempts",
			WorkerID:  workerID,
			CreatedAt: last.CreatedAt.UTC(),
			AttemptID: last.AttemptID,
		})
		if err != nil {
			return WorkerAttemptsPage{}, err
		}
		page.Next = next
	}
	return page, nil
}

func (s *WorkerAdminService) ListHeartbeats(ctx context.Context, workerID, cursor string, limit int) (WorkerHeartbeatsPage, error) {
	if !valid(workerID, 64) || limit < 1 || limit > 100 {
		return WorkerHeartbeatsPage{}, d.ErrInvalidRequest
	}
	var before *ports.WorkerHeartbeatCursor
	if cursor != "" {
		var c workerHeartbeatCursor
		if err := decodeOpaqueCursor(cursor, &c); err != nil || c.Kind != "worker_heartbeats" || c.WorkerID != workerID || c.ReceivedAt.IsZero() || c.SeqID == 0 {
			return WorkerHeartbeatsPage{}, d.ErrInvalidRequest
		}
		before = &ports.WorkerHeartbeatCursor{ReceivedAt: c.ReceivedAt.UTC(), SeqID: c.SeqID}
	}
	records, err := s.store.ListWorkerHeartbeats(ctx, workerID, before, limit+1, s.retention)
	if err != nil {
		return WorkerHeartbeatsPage{}, err
	}
	hasMore := len(records) > limit
	if hasMore {
		records = records[:limit]
	}
	samples := make([]d.HeartbeatSample, len(records))
	for i, rec := range records {
		samples[i] = rec.Sample
	}
	page := WorkerHeartbeatsPage{
		Heartbeats:          samples,
		RetentionSeconds:    int64(s.retention / time.Second),
		CollectionStartedAt: s.collectionStartedAt,
	}
	if hasMore {
		last := records[len(records)-1]
		next, err := encodeOpaqueCursor(workerHeartbeatCursor{
			Kind:       "worker_heartbeats",
			WorkerID:   workerID,
			ReceivedAt: last.Sample.ReceivedAt.UTC(),
			SeqID:      last.SeqID,
		})
		if err != nil {
			return WorkerHeartbeatsPage{}, err
		}
		page.Next = next
	}
	return page, nil
}

func (s *WorkerAdminService) Drain(ctx context.Context, workerID, expectedRegistrationID string) (d.DrainResult, error) {
	if !valid(workerID, 64) || !valid(expectedRegistrationID, 64) {
		return d.DrainResult{}, d.ErrInvalidRequest
	}
	res, err := s.store.DrainWorker(ctx, workerID, expectedRegistrationID)
	if err != nil {
		return d.DrainResult{}, err
	}
	if res.Worker.Capabilities == nil {
		res.Worker.Capabilities = []d.WorkerCapability{}
	}
	return res, nil
}
