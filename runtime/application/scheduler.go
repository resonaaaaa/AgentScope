package application

import (
	"context"
	"log/slog"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

type Scheduler struct{ db ports.SchedulerStore }

func NewScheduler(db ports.SchedulerStore) *Scheduler { return &Scheduler{db} }

func (s *Scheduler) Worker(ctx context.Context, id string) (d.Worker, error) {
	return s.db.Worker(ctx, id)
}

func (s *Scheduler) Register(ctx context.Context, id string, r d.Registration) (d.Worker, error) {
	if !valid(id, 64) || r.MaxConcurrency < 1 || r.MaxConcurrency > 1024 || len(r.Capabilities) < 1 || len(r.Capabilities) > 128 {
		return d.Worker{}, d.ErrInvalidTaskInput
	}
	seen := map[d.WorkerCapability]bool{}
	for _, c := range r.Capabilities {
		if seen[c] || !valid(c.AgentType, 128) || !valid(c.AgentVersion, 64) || !valid(c.SchemaVersion, 64) {
			return d.Worker{}, d.ErrInvalidTaskInput
		}
		seen[c] = true
	}
	return s.db.Register(ctx, id, r)
}

func (s *Scheduler) Touch(ctx context.Context, id string, drain bool) (d.Worker, error) {
	return s.db.Touch(ctx, id, drain)
}

func (s *Scheduler) Claim(ctx context.Context, id, key string) (*d.Assignment, error) {
	if !valid(key, 128) {
		return nil, d.ErrInvalidTaskInput
	}
	return s.db.Claim(ctx, id, key)
}

func (s *Scheduler) Act(ctx context.Context, id, attempt string, token uint64, action d.Action) (d.Lease, error) {
	if token == 0 || attempt == "" || action != d.Start && action != d.Renew && action != d.Release {
		return d.Lease{}, d.ErrInvalidTaskInput
	}
	return s.db.Act(ctx, id, attempt, token, action)
}

func (s *Scheduler) Run(ctx context.Context) {
	done := make(chan struct{})
	go func() { defer close(done); loop(ctx, 5*time.Second, "heartbeat", s.db.MarkOffline) }()
	loop(ctx, time.Second, "lease", s.db.Reap)
	<-done
}

func loop(ctx context.Context, interval time.Duration, name string, f func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := f(ctx); err != nil && ctx.Err() == nil {
			slog.Error("scheduler scan failed", "scan", name)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
