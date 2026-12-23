package application

import (
	"context"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func (s *Service) Result(ctx context.Context, owner, id string) (d.TaskResult, error) {
	if !valid(owner, 64) {
		return d.TaskResult{}, d.ErrUnauthorized
	}
	return s.store.Result(ctx, owner, id)
}

func (s *Scheduler) Submit(ctx context.Context, worker, id string, action d.Action, v d.Submission) error {
	if !valid(worker, 64) || !valid(id, 36) || v.FencingToken == 0 || v.RunID != "" && !valid(v.RunID, 36) {
		return d.ErrInvalidTaskInput
	}
	switch action {
	case d.Complete:
		if v.RunID == "" || v.Failure != nil {
			return d.ErrInvalidTaskInput
		}
		raw, ok := d.NormalizeResult(v.Result)
		if !ok {
			return d.ErrInvalidTaskInput
		}
		v.Result = raw
	case d.Fail:
		if v.Result != nil || v.Failure == nil || !valid(v.Failure.Code, 64) || !valid(v.Failure.Message, 1024) {
			return d.ErrInvalidTaskInput
		}
	case d.ConfirmCancel, d.BindRun:
		if v.Result != nil || v.Failure != nil || action == d.BindRun && v.RunID == "" {
			return d.ErrInvalidTaskInput
		}
	default:
		return d.ErrInvalidTaskInput
	}
	return s.db.Submit(ctx, worker, id, action, v)
}
