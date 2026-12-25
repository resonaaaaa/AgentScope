package mysql

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"strconv"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

func (s *Store) GetExecutionSummary(ctx context.Context, owner, taskID string) (d.ExecutionSummary, error) {
	var out d.ExecutionSummary
	err := s.readSnapshot(ctx, func(tr *sql.Tx, observedAt time.Time) error {
		out.ObservedAt = observedAt
		var (
			t          d.ExecutionTaskSummary
			selectedCP sql.NullString
			traceP     sql.NullString
		)
		err := tr.QueryRowContext(ctx,
			`SELECT id, agent_type, agent_version, schema_version, status, version, attempt_count,
			        created_at, updated_at, started_at, finished_at, IFNULL(error_code,''), selected_checkpoint_id, traceparent
			 FROM tasks
			 WHERE owner_id = ? AND id = ?`,
			owner, taskID,
		).Scan(
			&t.TaskID, &t.AgentType, &t.AgentVersion, &t.SchemaVersion, &t.Status, &t.Version, &t.AttemptCount,
			&t.CreatedAt, &t.UpdatedAt, &t.StartedAt, &t.FinishedAt, &t.ErrorCode, &selectedCP, &traceP,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return d.ErrTaskNotFound
		}
		if err != nil {
			return storage(err)
		}
		t.CreatedAt = t.CreatedAt.UTC()
		t.UpdatedAt = t.UpdatedAt.UTC()
		if t.StartedAt != nil {
			u := t.StartedAt.UTC()
			t.StartedAt = &u
		}
		if t.FinishedAt != nil {
			u := t.FinishedAt.UTC()
			t.FinishedAt = &u
		}
		if selectedCP.Valid {
			t.SelectedCheckpointID = selectedCP.String
		}
		if traceP.Valid {
			t.TraceID = d.ParseTraceID(traceP.String)
		}
		out.Task = t

		// Load active lease for this task if unexpired at observedAt.
		var (
			leaseAttemptID string
			leaseWorkerID  string
			leaseRenewedAt time.Time
			leaseExpiresAt time.Time
			hasLease       bool
		)
		err = tr.QueryRowContext(ctx,
			`SELECT attempt_id, worker_id, renewed_at, expires_at
			 FROM task_leases
			 WHERE task_id = ? AND expires_at > ?`,
			taskID, observedAt,
		).Scan(&leaseAttemptID, &leaseWorkerID, &leaseRenewedAt, &leaseExpiresAt)
		if err == nil {
			hasLease = true
			leaseRenewedAt = leaseRenewedAt.UTC()
			leaseExpiresAt = leaseExpiresAt.UTC()
		} else if !errors.Is(err, sql.ErrNoRows) {
			return storage(err)
		}

		rows, err := tr.QueryContext(ctx,
			`SELECT id, attempt_number, status, worker_id, run_id, created_at, started_at, finished_at,
			        error_code, IFNULL(resume_checkpoint_id,''), resumed_at, traceparent
			 FROM task_attempts
			 WHERE task_id = ?
			 ORDER BY attempt_number ASC`,
			taskID,
		)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()

		attempts := []d.ExecutionAttemptSummary{}
		for rows.Next() {
			var (
				a      d.ExecutionAttemptSummary
				aTrace sql.NullString
			)
			if err := rows.Scan(
				&a.AttemptID, &a.AttemptNumber, &a.Status, &a.WorkerID, &a.RunID,
				&a.CreatedAt, &a.StartedAt, &a.FinishedAt, &a.ErrorCode,
				&a.ResumeCheckpointID, &a.ResumedAt, &aTrace,
			); err != nil {
				return storage(err)
			}
			a.CreatedAt = a.CreatedAt.UTC()
			if a.StartedAt != nil {
				u := a.StartedAt.UTC()
				a.StartedAt = &u
			}
			if a.FinishedAt != nil {
				u := a.FinishedAt.UTC()
				a.FinishedAt = &u
			}
			if a.ResumedAt != nil {
				u := a.ResumedAt.UTC()
				a.ResumedAt = &u
			}
			if aTrace.Valid {
				a.TraceID = d.ParseTraceID(aTrace.String)
			}
			if hasLease && a.AttemptID == leaseAttemptID && a.WorkerID != nil && *a.WorkerID == leaseWorkerID {
				a.CurrentLease = &d.ExecutionLeaseSummary{
					RenewedAt: leaseRenewedAt,
					ExpiresAt: leaseExpiresAt,
				}
			}
			attempts = append(attempts, a)
		}
		if err := rows.Err(); err != nil {
			return storage(err)
		}
		out.Attempts = attempts
		return nil
	})
	return out, err
}

func (s *Store) GetAttemptBinding(ctx context.Context, owner, taskID, attemptID string) (ports.AttemptBinding, error) {
	var (
		b        ports.AttemptBinding
		workerID sql.NullString
		runID    sql.NullString
		finished sql.NullTime
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT a.task_id, a.id, a.worker_id, a.run_id, a.status, a.finished_at
		 FROM task_attempts a
		 JOIN tasks t ON t.id = a.task_id
		 WHERE t.owner_id = ? AND a.task_id = ? AND a.id = ?`,
		owner, taskID, attemptID,
	).Scan(&b.TaskID, &b.AttemptID, &workerID, &runID, &b.Status, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.AttemptBinding{}, d.ErrTaskNotFound
	}
	if err != nil {
		return ports.AttemptBinding{}, storage(err)
	}
	b.OwnerID = owner
	if workerID.Valid {
		b.WorkerID = workerID.String
	}
	if runID.Valid {
		b.RunID = runID.String
	}
	b.Terminal = finished.Valid || b.Status == "succeeded" || b.Status == "failed" || b.Status == "cancelled" || b.Status == "lost"
	return b, nil
}

func (s *Store) GetCheckpointMetadata(ctx context.Context, owner, taskID, checkpointID string) (d.CheckpointMetadata, error) {
	var m d.CheckpointMetadata
	err := s.db.QueryRowContext(ctx,
		"SELECT "+checkpointColumns+" FROM task_checkpoints c JOIN tasks t ON t.id = c.task_id WHERE t.owner_id = ? AND c.task_id = ? AND c.id = ?",
		owner, taskID, checkpointID,
	).Scan(fields(&m)...)
	if errors.Is(err, sql.ErrNoRows) {
		return d.CheckpointMetadata{}, d.ErrTaskNotFound
	}
	if err != nil {
		return d.CheckpointMetadata{}, storage(err)
	}
	m.CreatedAt = m.CreatedAt.UTC()
	return m, nil
}

func (s *Store) GetCheckpointRawState(ctx context.Context, owner, taskID, checkpointID string) ([]byte, error) {
	var state []byte
	err := s.db.QueryRowContext(ctx,
		`SELECT p.state
		 FROM task_checkpoints c
		 JOIN tasks t ON t.id = c.task_id
		 JOIN task_checkpoint_payloads p ON p.checkpoint_id = c.id
		 WHERE t.owner_id = ? AND c.task_id = ? AND c.id = ?`,
		owner, taskID, checkpointID,
	).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, d.ErrTaskNotFound
	}
	if err != nil {
		return nil, storage(err)
	}
	return state, nil
}

func (s *Store) ListEffects(ctx context.Context, owner, taskID string, before *ports.EffectCursor, limit int) ([]ports.EffectRecord, error) {
	var out []ports.EffectRecord
	err := s.readSnapshot(ctx, func(tr *sql.Tx, _ time.Time) error {
		var one int
		if err := tr.QueryRowContext(ctx, "SELECT 1 FROM tasks WHERE owner_id = ? AND id = ?", owner, taskID).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return d.ErrTaskNotFound
			}
			return storage(err)
		}
		q := `SELECT effect_id, task_id, effect_key, attempt_id, created_at, OCTET_LENGTH(output)
		      FROM task_effects
		      WHERE task_id = ?`
		args := []any{taskID}
		if before != nil {
			q += " AND (created_at > ? OR (created_at = ? AND effect_id > ?))"
			args = append(args, before.CreatedAt.UTC(), before.CreatedAt.UTC(), before.EffectID)
		}
		q += " ORDER BY created_at ASC, effect_id ASC LIMIT ?"
		args = append(args, limit)

		rows, err := tr.QueryContext(ctx, q, args...)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()
		out = []ports.EffectRecord{}
		for rows.Next() {
			var r ports.EffectRecord
			if err := rows.Scan(&r.EffectID, &r.TaskID, &r.EffectKey, &r.AttemptID, &r.CreatedAt, &r.OutputBytes); err != nil {
				return storage(err)
			}
			r.CreatedAt = r.CreatedAt.UTC()
			out = append(out, r)
		}
		return storage(rows.Err())
	})
	return out, err
}

func (s *Store) GetEffectRaw(ctx context.Context, owner, taskID, effectID string) (ports.EffectRaw, error) {
	var r ports.EffectRaw
	err := s.db.QueryRowContext(ctx,
		`SELECT e.effect_id, e.task_id, e.effect_key, e.output
		 FROM task_effects e
		 JOIN tasks t ON t.id = e.task_id
		 WHERE t.owner_id = ? AND e.task_id = ? AND e.effect_id = ?`,
		owner, taskID, effectID,
	).Scan(&r.EffectID, &r.TaskID, &r.EffectKey, &r.Output)
	if errors.Is(err, sql.ErrNoRows) {
		return ports.EffectRaw{}, d.ErrTaskNotFound
	}
	if err != nil {
		return ports.EffectRaw{}, storage(err)
	}
	return r, nil
}

func (s *Store) ListEffectAccesses(ctx context.Context, owner, taskID, effectID, attemptID string, afterSeq uint64, limit int) ([]d.EffectAccessSummary, error) {
	var out []d.EffectAccessSummary
	err := s.readSnapshot(ctx, func(tr *sql.Tx, _ time.Time) error {
		var one int
		if err := tr.QueryRowContext(ctx, "SELECT 1 FROM tasks WHERE owner_id = ? AND id = ?", owner, taskID).Scan(&one); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return d.ErrTaskNotFound
			}
			return storage(err)
		}
		if attemptID != "" {
			if err := tr.QueryRowContext(ctx, "SELECT 1 FROM task_attempts WHERE task_id = ? AND id = ?", taskID, attemptID).Scan(&one); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return d.ErrTaskNotFound
				}
				return storage(err)
			}
		}

		var keyHash []byte
		if effectID != "" {
			var rawKey string
			err := tr.QueryRowContext(ctx, "SELECT effect_key FROM task_effects WHERE task_id = ? AND effect_id = ?", taskID, effectID).Scan(&rawKey)
			if errors.Is(err, sql.ErrNoRows) {
				return d.ErrTaskNotFound
			}
			if err != nil {
				return storage(err)
			}
			h := sha256.Sum256([]byte(rawKey))
			keyHash = h[:]
		}

		q := `SELECT seq, task_id, attempt_id, effect_id, action, outcome, created_at
		      FROM task_effect_accesses
		      WHERE task_id = ? AND seq > ?`
		args := []any{taskID, afterSeq}
		if keyHash != nil {
			q += " AND effect_key_hash = ?"
			args = append(args, keyHash)
		}
		if attemptID != "" {
			q += " AND attempt_id = ?"
			args = append(args, attemptID)
		}
		q += " ORDER BY seq ASC LIMIT ?"
		args = append(args, limit)

		rows, err := tr.QueryContext(ctx, q, args...)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()
		out = []d.EffectAccessSummary{}
		for rows.Next() {
			var (
				seq uint64
				a   d.EffectAccessSummary
			)
			if err := rows.Scan(&seq, &a.TaskID, &a.AttemptID, &a.EffectID, &a.Action, &a.Outcome, &a.CreatedAt); err != nil {
				return storage(err)
			}
			a.AccessSeq = strconv.FormatUint(seq, 10)
			a.CreatedAt = a.CreatedAt.UTC()
			out = append(out, a)
		}
		return storage(rows.Err())
	})
	return out, err
}
