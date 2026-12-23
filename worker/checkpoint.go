package worker

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type CheckpointMetadata = d.CheckpointMetadata
type CheckpointSnapshot = d.CheckpointSnapshot

// Resume returns the pinned startup snapshot, or nil on a fresh execution.
// Latest reads the most recent commit, which may differ after a historical selection.
type Checkpoints interface {
	Save(context.Context, json.RawMessage) (CheckpointMetadata, error)
	SaveWithID(context.Context, string, json.RawMessage) (CheckpointMetadata, error)
	Latest(context.Context) (*CheckpointSnapshot, error)
	Resume() *CheckpointSnapshot
}

type EffectJournal interface {
	Record(context.Context, string, json.RawMessage) error
	Lookup(context.Context, string) (json.RawMessage, bool, error)
}

func (e *Execution) Checkpoint() Checkpoints { return e.recovery }
func (e *Execution) Effects() EffectJournal  { return e.recovery }

type Migration func(context.Context, json.RawMessage) (json.RawMessage, error)
type transition struct{ from, to AgentKey }

// RegisterMigration installs a direct conversion. No implicit migration chains.
func (r *Registry) RegisterMigration(from, to AgentKey, m Migration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := transition{from, to}
	if r.frozen || m == nil || from == to || from.Type != to.Type || !valid(from.Version, 64) || !valid(from.SchemaVersion, 64) || r.factories[to] == nil || r.migrations[key] != nil {
		return errors.New("invalid checkpoint migration")
	}
	if r.migrations == nil {
		r.migrations = make(map[transition]Migration)
	}
	r.migrations[key] = m
	return nil
}

type recovery struct {
	worker   worker
	path     string
	token    uint64
	target   AgentKey
	source   string
	snapshot *CheckpointSnapshot
}

func (c *recovery) call(ctx context.Context, op d.RecoveryAction, v d.RecoveryRequest) (d.RecoveryResponse, error) {
	ctx, span := telemetry.Tracer().Start(ctx, "agentscope."+string(op))
	defer span.End()
	telemetry.Attr(ctx, "checkpoint.id", v.CheckpointID)
	v.FencingToken = c.token
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	for {
		var out d.RecoveryResponse
		status, err := c.worker.post(ctx, c.path+string(op), "", v, &out)
		if err == nil && status == 200 {
			if out.Checkpoint != nil {
				telemetry.Attr(ctx, "checkpoint.id", out.Checkpoint.ID)
			}
			return out, nil
		}
		if status >= 400 && status < 500 {
			switch {
			case errors.Is(err, d.ErrCheckpointCorrupt), errors.Is(err, d.ErrEffectCorrupt), errors.Is(err, d.ErrCheckpointNotFound), errors.Is(err, d.ErrIdempotencyConflict):
				return out, &AgentError{Code: err.Error(), Message: "recovery request rejected", Cause: err}
			default:
				return out, err
			}
		}
		select {
		case <-ctx.Done():
			return out, &AgentError{Code: "recovery_unavailable", Message: "recovery service unavailable", Retryable: true, Cause: ctx.Err()}
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (c *recovery) Save(ctx context.Context, state json.RawMessage) (CheckpointMetadata, error) {
	return c.SaveWithID(ctx, d.NewID(), state)
}

func (c *recovery) SaveWithID(ctx context.Context, id string, state json.RawMessage) (CheckpointMetadata, error) {
	raw, ok := d.NormalizeResult(state)
	if !ok || string(raw) == "null" || !valid(id, 128) {
		return CheckpointMetadata{}, d.ErrInvalidTaskInput
	}
	out, err := c.call(ctx, d.SaveCheckpoint, d.RecoveryRequest{RequestID: id, State: raw})
	if err != nil {
		return CheckpointMetadata{}, err
	}
	if out.Checkpoint == nil || out.Checkpoint.ID == "" {
		return CheckpointMetadata{}, d.ErrCheckpointCorrupt
	}
	return out.Checkpoint.CheckpointMetadata, nil
}

func (c *recovery) Resume() *CheckpointSnapshot {
	if c.snapshot == nil {
		return nil
	}
	cp := *c.snapshot
	cp.State = append(json.RawMessage(nil), cp.State...)
	return &cp
}

func (c *recovery) Latest(ctx context.Context) (*CheckpointSnapshot, error) { return c.load(ctx, "") }

func (c *recovery) load(ctx context.Context, id string) (*CheckpointSnapshot, error) {
	out, err := c.call(ctx, d.LoadCheckpoint, d.RecoveryRequest{CheckpointID: id})
	if err != nil {
		return nil, err
	}
	cp := out.Checkpoint
	if id != "" && (cp == nil || cp.ID != id) {
		return nil, &AgentError{Code: "checkpoint_not_found", Message: "recovery source missing"}
	}
	if cp == nil {
		return nil, nil
	}
	from := AgentKey{cp.AgentType, cp.AgentVersion, cp.SchemaVersion}
	if from == c.target {
		return cp, nil
	}
	r := c.worker.registry
	r.mu.RLock()
	migrate := r.migrations[transition{from, c.target}]
	r.mu.RUnlock()
	if migrate == nil {
		return nil, &AgentError{Code: "checkpoint_incompatible", Message: "no matching checkpoint migration"}
	}
	data, err := migrate(ctx, cp.State)
	raw, ok := d.NormalizeResult(data)
	if err != nil || !ok || string(raw) == "null" {
		return nil, &AgentError{Code: "checkpoint_migration_failed", Message: "checkpoint conversion failed", Cause: err}
	}
	// Metadata describes the original producer. Converted state is never written implicitly.
	cp.State = raw
	return cp, nil
}

func (c *recovery) Record(ctx context.Context, key string, output json.RawMessage) error {
	raw, ok := d.NormalizeResult(output)
	if !ok || !valid(key, 128) {
		return d.ErrInvalidTaskInput
	}
	_, err := c.call(ctx, d.RecordEffect, d.RecoveryRequest{EffectKey: key, Output: raw})
	return err
}

func (c *recovery) Lookup(ctx context.Context, key string) (json.RawMessage, bool, error) {
	out, err := c.call(ctx, d.LookupEffect, d.RecoveryRequest{EffectKey: key})
	return out.Output, out.Output != nil, err
}
