package mysql

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	driver "github.com/go-sql-driver/mysql"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func (s *Store) Result(ctx context.Context, owner, id string) (d.TaskResult, error) {
	var v d.TaskResult
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT r.task_id,r.attempt_id,r.result,r.created_at
 FROM task_results r JOIN tasks t ON t.id=r.task_id AND t.current_attempt_id=r.attempt_id
 WHERE t.owner_id=? AND t.id=? AND t.status='succeeded'`, owner, id).Scan(&v.TaskID, &v.AttemptID, &raw, &v.CreatedAt)
	v.Result = raw
	return v, storage(err)
}

// Serialize replay checks on the task row before checking the current lease.
// An acknowledged submission can be replayed after its lease has been deleted.
func (s *Store) Submit(ctx context.Context, worker, id string, action d.Action, v d.Submission) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return d.ErrInvalidTaskInput
	}
	digest := sha256.Sum256(append([]byte(action), raw...))
	return s.schedule(ctx, func(t tx) error {
		var task string
		var prior []byte
		var run string
		err := t.QueryRowContext(ctx, `SELECT t.id FROM tasks t JOIN task_attempts a ON t.id=a.task_id
 WHERE a.id=? AND a.worker_id=? AND a.fencing_token=? FOR UPDATE OF t`, id, worker, v.FencingToken).Scan(&task)
		if errors.Is(err, sql.ErrNoRows) {
			return d.ErrLeaseLost
		}
		if err != nil {
			return storage(err)
		}
		err = t.QueryRowContext(ctx, "SELECT submission_hash,IFNULL(run_id,'') FROM task_attempts WHERE id=?", id).Scan(&prior, &run)
		if err != nil {
			return storage(err)
		}
		if prior != nil {
			if bytes.Equal(prior, digest[:]) {
				return nil
			}
			return d.ErrIdempotencyConflict
		}
		a, now, err := t.assignment(ctx, task, id, worker, false)
		if err != nil {
			return err
		}
		if a.Attempt.Status != "running" || a.Attempt.StartedAt == nil || a.Lease.FencingToken != v.FencingToken {
			return d.ErrLeaseLost
		}
		if run != "" && run != v.RunID {
			return d.ErrIdempotencyConflict
		}
		if action == d.BindRun {
			if a.Task.Status == d.CancelRequested {
				return d.ErrTaskStateConflict
			}
			if run != "" {
				return nil
			}
			_, err = t.ExecContext(ctx, "UPDATE task_attempts SET run_id=? WHERE id=?", v.RunID, id)
			var dupe *driver.MySQLError
			if errors.As(err, &dupe) && dupe.Number == 1062 {
				return d.ErrIdempotencyConflict
			}
			return storage(err)
		}
		if run != v.RunID {
			return d.ErrTaskStateConflict
		}
		return t.resolve(ctx, a, now, action, v, digest[:])
	})
}

type attemptOutcome struct {
	status, kind    string
	reason, message string
	next            d.TaskStatus
	taskError       string
	digest          []byte
}

func (t tx) resolve(ctx context.Context, a d.Assignment, now time.Time, action d.Action, v d.Submission, digest []byte) error {
	task := a.Task
	out := attemptOutcome{digest: digest}
	switch {
	case task.Status == d.CancelRequested:
		out.next, out.status, out.kind, out.reason = d.Cancelled, "cancelled", "AttemptCancelled", "user_cancelled"
	case action == d.ConfirmCancel:
		return d.ErrTaskStateConflict
	case action == d.Fail || action == d.Complete:
		f := v.Failure
		if !now.Before(a.Attempt.StartedAt.Add(time.Duration(task.Policy.TimeoutSeconds) * time.Second)) {
			f = &d.Failure{Code: "attempt_timeout", Message: "attempt timed out", Retryable: true}
		}
		if f == nil {
			out.next, out.status, out.kind = d.Succeeded, "succeeded", "AttemptSucceeded"
			_, err := t.ExecContext(ctx, "INSERT INTO task_results(task_id,attempt_id,result,created_at) VALUES(?,?,?,?)", task.ID, a.Attempt.ID, []byte(v.Result), now)
			if err != nil {
				return storage(err)
			}
		} else {
			out.status, out.kind = "failed", "AttemptFailed"
			out.reason, out.message = f.Code, f.Message
			out.next, out.taskError = d.Failed, f.Code
			if f.Retryable {
				out.next, out.taskError = task.Recovery(now)
			}
		}
	default:
		return d.ErrInvalidTaskInput
	}
	return t.settle(ctx, a, now, out)
}

// All terminal paths consume the locked lease and publish both events in the same transaction.
func (t tx) settle(ctx context.Context, a d.Assignment, now time.Time, out attemptOutcome) error {
	task, l := a.Task, a.Lease
	prev := task.Status
	_, err := t.ExecContext(ctx, `UPDATE task_attempts SET status=?,finished_at=?,error_code=NULLIF(?,''),error_message=NULLIF(?,''),submission_hash=?
 WHERE id=? AND worker_id=? AND fencing_token=?`, out.status, now, out.reason, out.message, out.digest, l.AttemptID, l.WorkerID, l.FencingToken)
	if err != nil {
		return storage(err)
	}
	if err = t.emit(ctx, task, out.kind, l.AttemptID, out.reason, now); err != nil {
		return err
	}
	task.ErrorCode = out.taskError
	next := out.next
	if err = task.Transition(next, now); err != nil {
		return err
	}
	if next != d.Succeeded {
		task.CurrentAttemptID = nil
	}
	if err = t.Update(ctx, task, prev, task.Version-1); err != nil {
		return err
	}
	_, err = t.ExecContext(ctx, "DELETE FROM task_leases WHERE task_id=? AND attempt_id=? AND fencing_token=?", task.ID, l.AttemptID, l.FencingToken)
	if err != nil {
		return storage(err)
	}
	event := map[d.TaskStatus]string{d.Succeeded: "TaskSucceeded", d.Pending: "TaskRetrying", d.Cancelled: "TaskCancelled", d.Failed: "TaskFailed"}[next]
	return t.emit(ctx, task, event, l.AttemptID, task.ErrorCode, now)
}
