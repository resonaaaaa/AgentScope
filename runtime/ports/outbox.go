package ports

import (
	"context"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type EventPublisher interface {
	Publish(context.Context, d.OutboxEvent) error
}

type OutboxStore interface {
	ClaimEvents(context.Context, int) ([]d.OutboxEvent, error)
	SettleEvent(context.Context, d.OutboxEvent, bool) error
}

// LagAwareOutboxStore optionally returns the database-clock end-to-end delivery lag
// (published_at - created_at in seconds) when a delivery settlement commits.
type LagAwareOutboxStore interface {
	SettleEventWithLag(context.Context, d.OutboxEvent, bool) (float64, bool, error)
}
