package ports

import (
	"context"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type Cursor struct {
	CreatedAt time.Time
	ID        string
}

type Reader interface {
	Result(context.Context, string, string) (d.TaskResult, error)
	CheckOwner(context.Context, string, string) error
	Get(context.Context, string, string) (d.Task, error)
	List(context.Context, string, d.TaskStatus, *Cursor, int) ([]d.Task, error)
	Events(context.Context, string, string, uint64, int) ([]d.TaskEvent, error)
	Attempts(context.Context, string, string) ([]d.Attempt, error)
}

// Tx is valid only during the callback. Reserve serializes contenders on owner/key.
type Tx interface {
	Reserve(context.Context, d.IdempotencyRecord) (d.IdempotencyRecord, error)
	Insert(context.Context, d.Task) error
	Lock(context.Context, string, string) (d.Task, error)
	Update(context.Context, d.Task, d.TaskStatus, uint64) error
	Append(context.Context, d.TaskEvent) error
	Enqueue(context.Context, d.TaskEvent) error
}

type Store interface {
	Checkpoints(context.Context, string, string, uint64, int) ([]d.CheckpointMetadata, error)
	SelectCheckpoint(context.Context, string, string, string) error
	ClearCheckpoints(context.Context, string, string) error
	Reader
	WithinTx(context.Context, func(Tx) error) error
}
