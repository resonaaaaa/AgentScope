package mysql

import (
	"context"
	"database/sql"
	"errors"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

// Read the database clock after acquiring locks, not before a lock wait.
func (t tx) assignment(ctx context.Context, id, attempt, worker string, reaping bool) (d.Assignment, time.Time, error) {
	var a d.Assignment
	var now time.Time
	var owner string
	lock := " FOR UPDATE"
	if reaping {
		lock += " SKIP LOCKED"
	}
	err := t.QueryRowContext(ctx, "SELECT owner_id FROM tasks WHERE id=?"+lock, id).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return a, now, d.ErrLeaseLost
	}
	if err != nil {
		return a, now, storage(err)
	}
	v, err := t.Lock(ctx, owner, id)
	if err != nil {
		return a, now, err
	}
	if v.CurrentAttemptID == nil || *v.CurrentAttemptID != attempt || (v.Status != d.Running && v.Status != d.CancelRequested) {
		return a, now, d.ErrLeaseLost
	}
	a.Task = v
	a.Attempt = d.Attempt{ID: attempt, TaskID: id, WorkerID: &worker, FencingToken: v.FencingToken}
	a.Lease = d.Lease{TaskID: id, AttemptID: attempt, WorkerID: worker, FencingToken: v.FencingToken}
	err = t.QueryRowContext(ctx, `SELECT l.expires_at,l.renewed_at,a.status,a.attempt_number,a.created_at,a.started_at
 FROM task_leases l JOIN task_attempts a ON a.id=l.attempt_id AND a.task_id=l.task_id
 AND a.worker_id=l.worker_id AND a.fencing_token=l.fencing_token
 WHERE l.task_id=? AND l.attempt_id=? AND l.worker_id=? AND l.fencing_token=?
 AND a.status IN ('leased','running') FOR UPDATE`, id, attempt, worker, v.FencingToken).Scan(&a.Lease.ExpiresAt, &a.Lease.RenewedAt, &a.Attempt.Status, &a.Attempt.Number, &a.Attempt.CreatedAt, &a.Attempt.StartedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return a, now, d.ErrLeaseLost
	}
	if err != nil {
		return a, now, storage(err)
	}
	now, err = t.now(ctx)
	if err != nil {
		return a, now, err
	}
	expired := !a.Lease.ExpiresAt.After(now) || v.DeadlinePassed(now)
	if expired != reaping {
		return a, now, d.ErrLeaseLost
	}
	return a, now, nil
}

func (s *Store) Act(ctx context.Context, worker, attempt string, token uint64, action d.Action) (d.Lease, error) {
	var result d.Lease
	err := s.schedule(ctx, func(t tx) error {
		var id string
		err := t.QueryRowContext(ctx, "SELECT task_id FROM task_attempts WHERE id=? AND worker_id=? AND fencing_token=?", attempt, worker, token).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return d.ErrLeaseLost
		}
		if err != nil {
			return storage(err)
		}
		a, now, err := t.assignment(ctx, id, attempt, worker, false)
		if err != nil {
			return err
		}
		if a.Lease.FencingToken != token {
			return d.ErrLeaseLost
		}
		result = a.Lease
		if action == d.Release {
			return t.finish(ctx, a, now, false)
		}
		if a.Task.Status == d.CancelRequested {
			return d.ErrTaskStateConflict
		}
		switch action {
		case d.Start:
			if a.Attempt.Status == "running" {
				return nil
			}
			_, err = t.ExecContext(ctx, "UPDATE task_attempts SET status='running',started_at=? WHERE id=? AND worker_id=? AND fencing_token=?", now, attempt, worker, token)
			if err != nil {
				return storage(err)
			}
			return t.emit(ctx, a.Task, "AttemptStarted", attempt, "", now)
		case d.Renew:
			if a.Attempt.Status != "running" {
				return d.ErrTaskStateConflict
			}
			result.RenewedAt = now
			result.ExpiresAt = a.Task.LeaseEnd(now)
			res, err := t.ExecContext(ctx, `UPDATE task_leases SET renewed_at=?,expires_at=? WHERE task_id=? AND attempt_id=? AND worker_id=? AND fencing_token=? AND expires_at>UTC_TIMESTAMP(6)`, now, result.ExpiresAt, id, attempt, worker, token)
			if err != nil {
				return storage(err)
			}
			n, err := res.RowsAffected()
			if err != nil {
				return storage(err)
			}
			if n != 1 {
				return d.ErrLeaseLost
			}
			return nil
		default:
			return d.ErrInvalidTaskInput
		}
	})
	if err != nil {
		return d.Lease{}, err
	}
	return result, nil
}

func (t tx) finish(ctx context.Context, a d.Assignment, now time.Time, lost bool) error {
	v, l := a.Task, a.Lease
	prev := v.Status
	status, kind, cause := "failed", "AttemptReleased", "worker_released"
	if lost {
		status, kind, cause = "lost", "AttemptLost", "lease_expired"
	} else if prev == d.CancelRequested {
		status, kind, cause = "cancelled", "AttemptCancelled", "user_cancelled"
	}
	next, code := v.Recovery(now)
	if code == "task_deadline_exceeded" {
		cause = code
	}
	_, err := t.ExecContext(ctx, "UPDATE task_attempts SET status=?,finished_at=?,error_code=? WHERE id=? AND worker_id=? AND fencing_token=?", status, now, cause, l.AttemptID, l.WorkerID, l.FencingToken)
	if err != nil {
		return storage(err)
	}
	if err = t.emit(ctx, v, kind, l.AttemptID, cause, now); err != nil {
		return err
	}
	if err = v.Transition(next, now); err != nil {
		return err
	}
	v.ErrorCode = code
	v.CurrentAttemptID = nil
	if err = t.Update(ctx, v, prev, v.Version-1); err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, "DELETE FROM task_leases WHERE task_id=? AND attempt_id=? AND fencing_token=?", v.ID, l.AttemptID, l.FencingToken)
	if err != nil {
		return storage(err)
	}
	event := map[d.TaskStatus]string{d.Cancelled: "TaskCancelled", d.Pending: "TaskRetrying", d.Failed: "TaskFailed"}[next]
	return t.emit(ctx, v, event, l.AttemptID, code, now)
}
