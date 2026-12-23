package application

import (
	"context"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func (s *Scheduler) Recovery(ctx context.Context, worker, id string, action d.RecoveryAction, v d.RecoveryRequest) (d.RecoveryResponse, error) {
	invalid := func() (d.RecoveryResponse, error) { return d.RecoveryResponse{}, d.ErrInvalidTaskInput }
	if !valid(worker, 64) || !valid(id, 36) || v.FencingToken == 0 {
		return invalid()
	}
	switch action {
	case d.SaveCheckpoint:
		if !valid(v.RequestID, 128) || v.CheckpointID != "" || v.EffectKey != "" || v.Output != nil {
			return invalid()
		}
		raw, ok := d.NormalizeResult(v.State)
		if !ok || string(raw) == "null" {
			return invalid()
		}
		v.State = raw
	case d.LoadCheckpoint:
		if v.RequestID != "" || v.State != nil || v.EffectKey != "" || v.Output != nil || v.CheckpointID != "" && !valid(v.CheckpointID, 36) {
			return invalid()
		}
	case d.RecordEffect, d.LookupEffect:
		if !valid(v.EffectKey, 128) || v.State != nil || v.CheckpointID != "" || v.RequestID != "" {
			return invalid()
		}
		if action == d.RecordEffect {
			raw, ok := d.NormalizeResult(v.Output)
			if !ok {
				return invalid()
			}
			v.Output = raw
		} else if v.Output != nil {
			return invalid()
		}
	default:
		return invalid()
	}
	return s.db.Recovery(ctx, worker, id, action, v)
}

func (s *Service) Checkpoints(ctx context.Context, owner, id string, after uint64, limit int) ([]d.CheckpointMetadata, error) {
	if !valid(owner, 64) || limit < 1 || limit > 100 {
		return nil, d.ErrInvalidTaskInput
	}
	return s.store.Checkpoints(ctx, owner, id, after, limit)
}

func (s *Service) SelectCheckpoint(ctx context.Context, owner, id, checkpoint string) error {
	if !valid(owner, 64) || !valid(checkpoint, 36) {
		return d.ErrInvalidTaskInput
	}
	return s.store.SelectCheckpoint(ctx, owner, id, checkpoint)
}

func (s *Service) ClearCheckpoints(ctx context.Context, owner, id string) error {
	if !valid(owner, 64) {
		return d.ErrUnauthorized
	}
	return s.store.ClearCheckpoints(ctx, owner, id)
}
