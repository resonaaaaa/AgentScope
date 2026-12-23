package ports

import (
	"context"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

// Each operation serializes its decisions with the corresponding database writes.
type SchedulerStore interface {
	Recovery(context.Context, string, string, d.RecoveryAction, d.RecoveryRequest) (d.RecoveryResponse, error)
	Worker(context.Context, string) (d.Worker, error)
	Register(context.Context, string, d.Registration) (d.Worker, error)
	Touch(context.Context, string, bool) (d.Worker, error)
	Claim(context.Context, string, string) (*d.Assignment, error)
	Act(context.Context, string, string, uint64, d.Action) (d.Lease, error)
	Submit(context.Context, string, string, d.Action, d.Submission) error
	MarkOffline(context.Context) error
	Reap(context.Context) error
}
