// Package query defines SDK run summaries in descending (start, RunID) order.
package query

import (
	"context"
	"github.com/resonaaaaa/AgentScope/agentscope"
	"time"
)

type Cursor struct {
	StartedAt time.Time
	RunID     string
}
type Filter struct {
	Status      string
	AgentType   string
	From, Until time.Time
	Before      *Cursor
	Limit       int
}
type Summary struct {
	Cursor
	AgentType, AgentVersion, Status string
	FinishedAt                      *time.Time
	Complete                        bool
	LastSequence                    uint64
}
type Page struct {
	Runs []Summary
	Next *Cursor
}
type Reader interface {
	ListRuns(context.Context, Filter) (Page, error)
}

func (f Filter) Validate() error {
	if f.Limit < 0 || f.Limit > 500 || f.Before != nil && (f.Before.StartedAt.IsZero() || f.Before.RunID == "") || !f.Until.IsZero() && !f.From.Before(f.Until) {
		return agentscope.ErrInvalidConfig
	}
	switch f.Status {
	case "", "running", "failed", "succeeded", "cancelled":
		return nil
	}
	return agentscope.ErrInvalidConfig
}
