package mysql

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

const (
	heartbeatQueueCapacity   = 4096
	heartbeatBatchSize       = 128
	heartbeatFlushInterval   = 200 * time.Millisecond
	heartbeatCleanupBatch    = 1000
	heartbeatCleanupInterval = 5 * time.Minute
)

type heartbeatEvent struct {
	workerID       string
	registrationID string
	registeredAt   time.Time
	status         d.WorkerStatus
	receivedAt     time.Time
}

type heartbeatCollector struct {
	db      *sql.DB
	ch      chan heartbeatEvent
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
	mu      sync.RWMutex
	closed  bool
	dropped atomic.Uint64
}

func newHeartbeatCollector(db *sql.DB) *heartbeatCollector {
	c := &heartbeatCollector{
		db:   db,
		ch:   make(chan heartbeatEvent, heartbeatQueueCapacity),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go c.run()
	return c
}

func (c *heartbeatCollector) enqueue(ev heartbeatEvent) {
	if c == nil {
		return
	}
	c.mu.RLock()
	if c.closed {
		c.mu.RUnlock()
		n := c.dropped.Add(1)
		slog.Warn("heartbeat sample dropped because collector is closed", "worker_id", ev.workerID, "dropped_total", n)
		return
	}
	select {
	case c.ch <- ev:
	default:
		n := c.dropped.Add(1)
		slog.Warn("heartbeat collector queue full, sample dropped", "worker_id", ev.workerID, "dropped_total", n)
	}
	c.mu.RUnlock()
}

func (c *heartbeatCollector) Dropped() uint64 {
	if c == nil {
		return 0
	}
	return c.dropped.Load()
}

func (c *heartbeatCollector) close(timeout time.Duration) int {
	if c == nil {
		return 0
	}
	c.once.Do(func() {
		c.mu.Lock()
		c.closed = true
		close(c.ch)
		c.mu.Unlock()
	})
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-c.done:
		return 0
	case <-timer.C:
		close(c.stop)
		remaining := len(c.ch)
		slog.Warn("heartbeat collector flush timed out", "unwritten_samples", remaining)
		return remaining
	}
}

func (c *heartbeatCollector) run() {
	defer close(c.done)
	ticker := time.NewTicker(heartbeatFlushInterval)
	defer ticker.Stop()
	batch := make([]heartbeatEvent, 0, heartbeatBatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := c.writeBatch(ctx, batch)
		cancel()
		if err != nil {
			n := c.dropped.Add(uint64(len(batch)))
			slog.Warn("heartbeat history batch write failed", "batch_size", len(batch), "dropped_total", n, "error", err)
		}
		batch = batch[:0]
	}
	for {
		select {
		case <-c.stop:
			return
		case ev, ok := <-c.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, ev)
			if len(batch) >= heartbeatBatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (c *heartbeatCollector) writeBatch(ctx context.Context, batch []heartbeatEvent) error {
	if len(batch) == 0 {
		return nil
	}
	var sb strings.Builder
	sb.WriteString("INSERT INTO worker_heartbeats(worker_id,registration_id,registered_at,status,received_at) VALUES ")
	args := make([]any, 0, len(batch)*5)
	for i, ev := range batch {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString("(?,?,?,?,?)")
		args = append(args, ev.workerID, ev.registrationID, ev.registeredAt.UTC(), string(ev.status), ev.receivedAt.UTC())
	}
	_, err := c.db.ExecContext(ctx, sb.String(), args...)
	return err
}

// FlushHeartbeats waits until currently queued heartbeat samples are persisted or ctx expires.
func (s *Store) FlushHeartbeats(ctx context.Context) error {
	if s.heartbeats == nil {
		return nil
	}
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		if len(s.heartbeats.ch) == 0 {
			// Give one flush interval for an in-flight batch to commit.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(heartbeatFlushInterval + 50*time.Millisecond):
				if len(s.heartbeats.ch) == 0 {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// CleanupHeartbeats deletes expired heartbeat history in bounded batches.
func (s *Store) CleanupHeartbeats(ctx context.Context, retention time.Duration) (int64, error) {
	if retention <= 0 {
		retention = 24 * time.Hour
	}
	secs := int64(retention / time.Second)
	var total int64
	for {
		res, err := s.db.ExecContext(ctx,
			`DELETE FROM worker_heartbeats WHERE received_at < TIMESTAMPADD(SECOND, -?, UTC_TIMESTAMP(6)) ORDER BY received_at, id LIMIT ?`,
			secs, heartbeatCleanupBatch,
		)
		if err != nil {
			return total, storage(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, storage(err)
		}
		total += n
		if n < heartbeatCleanupBatch || ctx.Err() != nil {
			return total, nil
		}
	}
}

// RunHeartbeatCleanup periodically removes expired heartbeat samples until ctx is cancelled.
func (s *Store) RunHeartbeatCleanup(ctx context.Context, retention time.Duration) {
	ticker := time.NewTicker(heartbeatCleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.CleanupHeartbeats(ctx, retention); err != nil && ctx.Err() == nil {
				slog.Warn("heartbeat history cleanup failed", "error", err)
			}
		}
	}
}
