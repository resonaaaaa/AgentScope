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
