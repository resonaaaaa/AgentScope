package mysql

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

const checkpointColumns = "c.id,c.task_id,c.attempt_id,c.sequence,c.agent_type,c.agent_version,c.schema_version,c.state_bytes,c.created_at"

func fields(m *d.CheckpointMetadata) []any {
	return []any{&m.ID, &m.TaskID, &m.AttemptID, &m.Sequence, &m.AgentType, &m.AgentVersion, &m.SchemaVersion, &m.StateBytes, &m.CreatedAt}
}

// Recovery uses the same task -> lease lock order as renewal and reaping.
// Neither a payload nor a sequence can become visible outside this transaction.
func (s *Store) Recovery(ctx context.Context, worker, id string, action d.RecoveryAction, v d.RecoveryRequest) (d.RecoveryResponse, error) {
	var out d.RecoveryResponse
	err := s.schedule(ctx, func(t tx) error {
		var task string
		err := t.QueryRowContext(ctx, "SELECT task_id FROM task_attempts WHERE id=? AND worker_id=? AND fencing_token=?", id, worker, v.FencingToken).Scan(&task)
		if errors.Is(err, sql.ErrNoRows) {
			return d.ErrLeaseLost
		}
		if err != nil {
			return storage(err)
		}
		a, now, err := t.assignment(ctx, task, id, worker, false)
		if err != nil {
			return err
		}
		if a.Lease.FencingToken != v.FencingToken {
			return d.ErrLeaseLost
		}
		if a.Task.Status != d.Running || a.Attempt.Status != "running" || a.Attempt.StartedAt == nil {
			return d.ErrTaskStateConflict
		}
		timeout := a.Attempt.StartedAt.Add(time.Duration(a.Task.Policy.TimeoutSeconds) * time.Second)
		if !now.Before(timeout) {
			return d.ErrLeaseLost
		}
		switch action {
		case d.SaveCheckpoint:
			out.Checkpoint, err = t.saveCheckpoint(ctx, a, now, v)
		case d.LoadCheckpoint:
			out.Checkpoint, err = t.loadCheckpoint(ctx, task, v.CheckpointID)
			if err == nil && v.CheckpointID != "" && v.CheckpointID == a.Lease.ResumeCheckpointID {
				res, e := t.ExecContext(ctx, "UPDATE task_attempts SET resumed_at=? WHERE id=? AND resumed_at IS NULL", now, id)
				if e != nil {
					return storage(e)
				}
				n, e := res.RowsAffected()
				if e != nil {
					return storage(e)
				}
				if n == 1 {
					err = t.checkpointEvent(ctx, a, now, "CheckpointResumed", v.CheckpointID)
				}
			}
		case d.RecordEffect, d.LookupEffect:
			out.Output, err = t.effect(ctx, a, now, v, action)
		default:
			return d.ErrInvalidTaskInput
		}
		if err != nil {
			return err
		}
		// Large payload writes may cross an expiry even though the lease is locked.
		now, err = t.now(ctx)
		if err != nil {
			return err
		}
		if !now.Before(timeout) || !now.Before(a.Lease.ExpiresAt) || a.Task.DeadlinePassed(now) {
			return d.ErrLeaseLost
		}
		return nil
	})
	if err != nil {
		return d.RecoveryResponse{}, err
	}
	return out, nil
}

func (t tx) saveCheckpoint(ctx context.Context, a d.Assignment, now time.Time, v d.RecoveryRequest) (*d.CheckpointSnapshot, error) {
	var cp d.CheckpointSnapshot
	var digest []byte
	h := sha256.Sum256(v.State)
	err := t.QueryRowContext(ctx, "SELECT "+checkpointColumns+",c.state_hash FROM task_checkpoints c WHERE attempt_id=? AND request_id=?", a.Attempt.ID, v.RequestID).Scan(append(fields(&cp.CheckpointMetadata), &digest)...)
	if err == nil {
		if !bytes.Equal(h[:], digest) {
			return nil, d.ErrIdempotencyConflict
		}
		return &cp, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, storage(err)
	}
	task := a.Task
	stateBytes := int64(len(v.State))
	cp.ID, cp.AttemptID, cp.TaskID, cp.CreatedAt = d.NewID(), a.Attempt.ID, task.ID, now
	cp.AgentType, cp.AgentVersion, cp.SchemaVersion = task.AgentType, task.AgentVersion, task.SchemaVersion
	cp.StateBytes = &stateBytes
	err = t.QueryRowContext(ctx, "SELECT COALESCE(MAX(sequence),0)+1 FROM task_checkpoints WHERE task_id=?", task.ID).Scan(&cp.Sequence)
	if err != nil {
		return nil, storage(err)
	}
	_, err = t.ExecContext(ctx, `INSERT INTO task_checkpoints
 (id,task_id,attempt_id,request_id,sequence,agent_type,agent_version,schema_version,state_hash,state_bytes,created_at)
 VALUES(?,?,?,?,?,?,?,?,?,?,?)`, cp.ID, task.ID, cp.AttemptID, v.RequestID, cp.Sequence, cp.AgentType, cp.AgentVersion, cp.SchemaVersion, h[:], stateBytes, now)
	if err != nil {
		return nil, storage(err)
	}
	_, err = t.ExecContext(ctx, "INSERT INTO task_checkpoint_payloads(checkpoint_id,state) VALUES(?,?)", cp.ID, []byte(v.State))
	if err != nil {
		return nil, storage(err)
	}
	// A historical selection remains in force until its branch makes new progress.
	_, err = t.ExecContext(ctx, "UPDATE tasks SET selected_checkpoint_id=NULL WHERE id=? AND selected_checkpoint_id IS NOT NULL", task.ID)
	if err != nil {
		return nil, storage(err)
	}
	return &cp, t.checkpointEvent(ctx, a, now, "CheckpointCreated", cp.ID)
}

func (t tx) checkpointEvent(ctx context.Context, a d.Assignment, now time.Time, kind, id string) error {
	payload, err := json.Marshal(map[string]string{"attempt_id": a.Attempt.ID, "checkpoint_id": id})
	if err != nil {
		return err
	}
	ev := d.TaskEvent{ID: d.NewID(), TaskID: a.Task.ID, Type: kind, Payload: payload, CreatedAt: now}
	if err = t.Append(ctx, ev); err != nil {
		return err
	}
	return t.Enqueue(ctx, ev)
}

func (t tx) loadCheckpoint(ctx context.Context, task, id string) (*d.CheckpointSnapshot, error) {
	var cp d.CheckpointSnapshot
	var payload, digest []byte
	q := "SELECT " + checkpointColumns + ",c.state_hash,p.state FROM task_checkpoints c LEFT JOIN task_checkpoint_payloads p ON p.checkpoint_id=c.id WHERE c.task_id=?"
	args := []any{task}
	if id != "" {
		q += " AND c.id=?"
		args = append(args, id)
	}
	err := t.QueryRowContext(ctx, q+" ORDER BY c.sequence DESC LIMIT 1", args...).Scan(append(fields(&cp.CheckpointMetadata), &digest, &payload)...)
	if errors.Is(err, sql.ErrNoRows) {
		if id == "" {
			return nil, nil
		}
		return nil, d.ErrCheckpointNotFound
	}
	if err != nil {
		return nil, storage(err)
	}
	h := sha256.Sum256(payload)
	if !bytes.Equal(h[:], digest) || !json.Valid(payload) {
		return nil, d.ErrCheckpointCorrupt
	}
	cp.State = payload
	return &cp, nil
}

// An effect key identifies one completed logical operation across all attempts.
func (t tx) effect(ctx context.Context, a d.Assignment, now time.Time, v d.RecoveryRequest, action d.RecoveryAction) (json.RawMessage, error) {
	keyHash := sha256.Sum256([]byte(v.EffectKey))
	var (
		effectID string
		payload  []byte
		digest   []byte
	)
	err := t.QueryRowContext(ctx, "SELECT effect_id,output,output_hash FROM task_effects WHERE task_id=? AND effect_key=?", a.Task.ID, v.EffectKey).Scan(&effectID, &payload, &digest)
	if err == nil {
		h := sha256.Sum256(payload)
		if !bytes.Equal(h[:], digest) || !json.Valid(payload) {
			return nil, d.ErrEffectCorrupt
		}
		if action == d.RecordEffect && !bytes.Equal(payload, v.Output) {
			return nil, d.ErrIdempotencyConflict
		}
		act, outcome := "lookup", "hit"
		if action == d.RecordEffect {
			act, outcome = "record", "reused"
		}
		if err := t.recordEffectAccess(ctx, a.Task.ID, keyHash[:], &effectID, a.Attempt.ID, act, outcome, now); err != nil {
			return nil, err
		}
		return payload, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, storage(err)
	}
	if action == d.LookupEffect {
		if err := t.recordEffectAccess(ctx, a.Task.ID, keyHash[:], nil, a.Attempt.ID, "lookup", "miss", now); err != nil {
			return nil, err
		}
		return nil, nil
	}
	effectID = d.NewID()
	h := sha256.Sum256(v.Output)
	_, err = t.ExecContext(ctx, "INSERT INTO task_effects(task_id,effect_key,effect_id,attempt_id,output,output_hash,created_at) VALUES(?,?,?,?,?,?,?)", a.Task.ID, v.EffectKey, effectID, a.Attempt.ID, []byte(v.Output), h[:], now)
	if err != nil {
		return nil, storage(err)
	}
	if err := t.recordEffectAccess(ctx, a.Task.ID, keyHash[:], &effectID, a.Attempt.ID, "record", "created", now); err != nil {
		return nil, err
	}
	return v.Output, nil
}

func (t tx) recordEffectAccess(ctx context.Context, taskID string, keyHash []byte, effectID *string, attemptID, action, outcome string, now time.Time) error {
	_, err := t.ExecContext(ctx,
		`INSERT INTO task_effect_accesses(task_id,effect_key_hash,effect_id,attempt_id,action,outcome,created_at)
		 VALUES(?,?,?,?,?,?,?)`,
		taskID, keyHash, effectID, attemptID, action, outcome, now,
	)
	return storage(err)
}

func (s *Store) Checkpoints(ctx context.Context, owner, id string, after uint64, limit int) ([]d.CheckpointMetadata, error) {
	if err := s.CheckOwner(ctx, owner, id); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+checkpointColumns+" FROM task_checkpoints c WHERE c.task_id=? AND c.sequence>? ORDER BY c.sequence LIMIT ?", id, after, limit)
	if err != nil {
		return nil, storage(err)
	}
	defer rows.Close()
	out := []d.CheckpointMetadata{}
	for rows.Next() {
		var m d.CheckpointMetadata
		if err = rows.Scan(fields(&m)...); err != nil {
			return nil, storage(err)
		}
		out = append(out, m)
	}
	return out, storage(rows.Err())
}

func (s *Store) SelectCheckpoint(ctx context.Context, owner, id, checkpoint string) error {
	return s.schedule(ctx, func(t tx) error {
		task, err := t.Lock(ctx, owner, id)
		if err != nil {
			return err
		}
		if task.Status != d.Pending {
			return d.ErrTaskStateConflict
		}
		if _, err = t.loadCheckpoint(ctx, id, checkpoint); err != nil {
			return err
		}
		_, err = t.ExecContext(ctx, "UPDATE tasks SET selected_checkpoint_id=? WHERE id=?", checkpoint, id)
		return storage(err)
	})
}

func (s *Store) ClearCheckpoints(ctx context.Context, owner, id string) error {
	return s.schedule(ctx, func(t tx) error {
		task, err := t.Lock(ctx, owner, id)
		if err != nil {
			return err
		}
		if task.Status != d.Succeeded && task.Status != d.Cancelled && task.Status != d.Failed {
			return d.ErrTaskStateConflict
		}
		_, err = t.ExecContext(ctx, "DELETE FROM task_checkpoints WHERE task_id=?", id)
		return storage(err)
	})
}
