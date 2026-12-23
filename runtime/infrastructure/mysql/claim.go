package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func (t tx) emit(ctx context.Context, v d.Task, kind, attempt, code string, now time.Time) error {
	payload, err := json.Marshal(map[string]any{"status": v.Status, "version": v.Version, "attempt_id": attempt, "fencing_token": v.FencingToken, "error_code": code})
	if err != nil {
		return err
	}
	e := d.TaskEvent{ID: d.NewID(), TaskID: v.ID, Type: kind, Payload: payload, CreatedAt: now}
	if err = t.Append(ctx, e); err != nil {
		return err
	}
	return t.Enqueue(ctx, e)
}

// Lock order is worker (capacity and idempotency), task, lease. Reapers never
// acquire a worker lock. Candidate selection skips busy rows, including across servers.
func (s *Store) Claim(ctx context.Context, worker, key string) (*d.Assignment, error) {
	var result *d.Assignment
	err := s.schedule(ctx, func(t tx) error {
		w, err := t.worker(ctx, worker)
		if err != nil {
			return err
		}
		now, err := t.now(ctx)
		if err != nil {
			return err
		}
		if w.Status == d.Offline || !w.LastHeartbeatAt.Add(d.HeartbeatTTL).After(now) {
			return d.ErrWorkerUnavailable
		}
		var owner, id, attempt string
		err = t.QueryRowContext(ctx, "SELECT task_id,id FROM task_attempts WHERE worker_id=? AND claim_id=?", worker, key).Scan(&id, &attempt)
		if err == nil {
			a, _, err := t.assignment(ctx, id, attempt, worker, false)
			if err != nil {
				return err
			}
			result = &a
			return t.traceLinks(ctx, result)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return storage(err)
		}
		if w.Status != d.Active {
			return d.ErrWorkerUnavailable
		}
		var used int
		if err = t.QueryRowContext(ctx, "SELECT COUNT(*) FROM task_leases WHERE worker_id=? AND expires_at>UTC_TIMESTAMP(6)", worker).Scan(&used); err != nil {
			return storage(err)
		}
		if used >= w.MaxConcurrency {
			return nil
		}
		err = t.QueryRowContext(ctx, `SELECT t.owner_id,t.id FROM tasks t FORCE INDEX(task_claim)
 WHERE t.status='pending' AND t.attempt_count<t.max_attempts
 AND (t.deadline_at IS NULL OR t.deadline_at>UTC_TIMESTAMP(6))
 AND EXISTS (SELECT 1 FROM worker_capabilities c WHERE c.worker_id=?
 AND c.agent_type=t.agent_type AND c.agent_version=t.agent_version AND c.schema_version=t.schema_version)
 ORDER BY t.priority DESC,t.created_at,t.id LIMIT 1 FOR UPDATE OF t SKIP LOCKED`, worker).Scan(&owner, &id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return storage(err)
		}
		v, err := t.Lock(ctx, owner, id)
		if err != nil {
			return err
		}
		now, err = t.now(ctx)
		if err != nil {
			return err
		}
		if v.DeadlinePassed(now) {
			return nil
		}
		attempt = d.NewID()
		v.CurrentAttemptID = &attempt
		v.FencingToken++
		v.AttemptCount++
		if err = v.Transition(d.Running, now); err != nil {
			return err
		}
		if err = t.Update(ctx, v, d.Pending, v.Version-1); err != nil {
			return err
		}
		a := d.Attempt{ID: attempt, TaskID: id, WorkerID: &worker, Number: int(v.AttemptCount), FencingToken: v.FencingToken, Status: "leased", CreatedAt: now}
		_, err = t.ExecContext(ctx, `INSERT INTO task_attempts(id,task_id,worker_id,claim_id,attempt_number,fencing_token,status,created_at)
 VALUES(?,?,?,?,?,?,?,?)`, attempt, id, worker, key, a.Number, a.FencingToken, a.Status, now)
		if err != nil {
			return storage(err)
		}
		l := d.Lease{TaskID: id, AttemptID: attempt, WorkerID: worker, FencingToken: v.FencingToken, ExpiresAt: v.LeaseEnd(now), RenewedAt: now}
		_, err = t.ExecContext(ctx, `INSERT INTO task_leases(task_id,attempt_id,worker_id,fencing_token,expires_at,renewed_at,created_at)
 VALUES(?,?,?,?,?,?,?)`, id, attempt, worker, l.FencingToken, l.ExpiresAt, now, now)
		if err != nil {
			return storage(err)
		}
		if err = t.emit(ctx, v, "AttemptLeased", attempt, "", now); err != nil {
			return err
		}
		result = &d.Assignment{Task: v, Attempt: a, Lease: l}
		return t.traceLinks(ctx, result)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (t tx) traceLinks(ctx context.Context, a *d.Assignment) error {
	rows, err := t.QueryContext(ctx, `SELECT traceparent,IFNULL(tracestate,'') FROM tasks WHERE id=? AND LENGTH(traceparent)>0
 UNION ALL SELECT traceparent,IFNULL(tracestate,'') FROM task_attempts WHERE task_id=? AND attempt_number=? AND LENGTH(traceparent)>0`, a.Task.ID, a.Task.ID, a.Attempt.Number-1)
	if err != nil {
		return storage(err)
	}
	defer rows.Close()
	for rows.Next() {
		var link d.TraceContext
		if err = rows.Scan(&link.Parent, &link.State); err != nil {
			return storage(err)
		}
		a.Links = append(a.Links, link)
	}
	return storage(rows.Err())
}
