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

type Dispatcher struct {
	Store     ports.OutboxStore
	Publisher ports.EventPublisher
}

func (d *Dispatcher) Run(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := d.Dispatch(ctx)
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

func (dsp *Dispatcher) Dispatch(ctx context.Context) (int, error) {
	batch, err := dsp.Store.ClaimEvents(ctx, 16)
	if err != nil {
		return 0, err
	}
	var wg sync.WaitGroup
	failures := make(chan error, len(batch))
	for _, event := range batch {
		wg.Go(func() {
			start := time.Now()
			publish, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			ok := dsp.Publisher.Publish(publish, event) == nil
			if err := dsp.Store.SettleEvent(ctx, event, ok); err != nil {
				failures <- err
				ok = false
			}
			telemetry.Duration(ctx, "outbox.delivery.duration", start)
			if ok {
				telemetry.Add(ctx, "outbox.delivered", 1)
			} else {
				telemetry.Add(ctx, "outbox.failed", 1)
				slog.Warn("outbox delivery unsuccessful", "event_id", event.ID, "attempt", event.Attempts)
			}
		})
	}
	wg.Wait()
	close(failures)
	return len(batch), <-failures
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
