package application

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

const (
	dispatcherInitGrace      = 30 * time.Second
	dispatcherStallThreshold = 30 * time.Second
	dispatcherDegradedErrors = 3
)

type DispatcherTracker struct {
	mu                  sync.Mutex
	startedAt           *time.Time
	lastPollCompletedAt *time.Time
	lastSuccessAt       *time.Time
	consecutiveErrors   int
	lastBatchSize       int
}

func NewDispatcherTracker() *DispatcherTracker {
	return &DispatcherTracker{}
}

type Dispatcher struct {
	Store     ports.OutboxStore
	Publisher ports.EventPublisher
	Progress  *DispatcherTracker
}

func (dsp *Dispatcher) Run(ctx context.Context) {
	if dsp.Progress != nil {
		now := time.Now().UTC().Truncate(time.Microsecond)
		dsp.Progress.mu.Lock()
		dsp.Progress.startedAt = &now
		dsp.Progress.mu.Unlock()
	}

	for ctx.Err() == nil {
		n, err := dsp.Dispatch(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Warn("outbox dispatch failed")
		}
		if n > 0 && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (dsp *Dispatcher) recordPoll(batchSize int, err error) {
	if dsp.Progress == nil {
		return
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	st := dsp.Progress
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.startedAt == nil {
		st.startedAt = &now
	}
	st.lastPollCompletedAt = &now
	st.lastBatchSize = batchSize
	if err == nil {
		st.lastSuccessAt = &now
		st.consecutiveErrors = 0
	} else {
		st.consecutiveErrors++
	}
}

// Status reports process-local dispatcher progress using the M5.5 health classification.
func (dsp *Dispatcher) Status(now time.Time) d.DispatcherProgress {
	if dsp.Progress == nil {
		return d.DispatcherProgress{Status: "initializing", ReasonCode: "not_started"}
	}
	now = now.UTC()
	st := dsp.Progress
	st.mu.Lock()
	defer st.mu.Unlock()

	out := d.DispatcherProgress{
		StartedAt:           st.startedAt,
		LastPollCompletedAt: st.lastPollCompletedAt,
		LastSuccessAt:       st.lastSuccessAt,
		ConsecutiveErrors:   st.consecutiveErrors,
		LastBatchSize:       st.lastBatchSize,
	}
	if st.startedAt == nil {
		out.Status = "initializing"
		out.ReasonCode = "not_started"
		return out
	}
	if st.lastPollCompletedAt == nil {
		if now.Sub(*st.startedAt) <= dispatcherInitGrace {
			out.Status = "initializing"
			out.ReasonCode = "awaiting_first_poll"
			return out
		}
		out.Status = "stalled"
		out.ReasonCode = "poll_stalled"
		return out
	}
	if now.Sub(*st.lastPollCompletedAt) > dispatcherStallThreshold {
		out.Status = "stalled"
		out.ReasonCode = "poll_stalled"
		return out
	}
	if st.consecutiveErrors >= dispatcherDegradedErrors {
		out.Status = "degraded"
		out.ReasonCode = "consecutive_dispatch_errors"
		return out
	}
	out.Status = "healthy"
	return out
}

func (dsp *Dispatcher) Dispatch(ctx context.Context) (int, error) {
	batch, err := dsp.Store.ClaimEvents(ctx, 16)
	if err != nil {
		dsp.recordPoll(0, err)
		return 0, err
	}
	var retries int64
	for _, ev := range batch {
		if ev.Attempts > 1 {
			retries++
		}
	}
	if retries > 0 {
		telemetry.Add(ctx, "outbox.retries", retries)
	}
	lagStore, supportsLag := dsp.Store.(ports.LagAwareOutboxStore)

	var wg sync.WaitGroup
	failures := make(chan error, len(batch))
	for _, event := range batch {
		wg.Go(func() {
			start := time.Now()
			publish, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			ok := dsp.Publisher.Publish(publish, event) == nil
			var (
				settleErr error
				lagSec    float64
				hasLag    bool
			)
			if supportsLag {
				lagSec, hasLag, settleErr = lagStore.SettleEventWithLag(ctx, event, ok)
			} else {
				settleErr = dsp.Store.SettleEvent(ctx, event, ok)
			}
			if settleErr != nil {
				failures <- settleErr
				ok = false
			}
			telemetry.Duration(ctx, "outbox.delivery.duration", start)
			if ok {
				telemetry.Add(ctx, "outbox.delivered", 1)
				if hasLag {
					telemetry.RecordFloat(ctx, "outbox.delivery.lag", lagSec)
				}
			} else {
				telemetry.Add(ctx, "outbox.failed", 1)
				slog.Warn("outbox delivery unsuccessful", "event_id", event.ID, "attempt", event.Attempts)
			}
		})
	}
	wg.Wait()
	close(failures)
	firstErr := <-failures
	dsp.recordPoll(len(batch), firstErr)
	return len(batch), firstErr
}

// Hub coalesces notifications. Only the database supplies event bodies.
type Hub struct {
	mu        sync.Mutex
	listeners map[string]map[chan struct{}]struct{}
}

func (h *Hub) Subscribe(task string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.listeners == nil {
		h.listeners = make(map[string]map[chan struct{}]struct{})
	}
	if h.listeners[task] == nil {
		h.listeners[task] = make(map[chan struct{}]struct{})
	}
	h.listeners[task][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.listeners[task], ch)
		if len(h.listeners[task]) == 0 {
			delete(h.listeners, task)
		}
	}
}

func (h *Hub) Publish(_ context.Context, e d.OutboxEvent) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.listeners[e.TaskID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return nil
}
