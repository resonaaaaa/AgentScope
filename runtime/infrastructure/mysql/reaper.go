package mysql

import (
	"context"
	"database/sql"
	"errors"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

// Scan without holding lease locks across transactions. Each candidate is
// revalidated under task -> lease locks so renewals and concurrent reapers serialize.
func (s *Store) Reap(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT task_id,attempt_id,worker_id FROM task_leases WHERE expires_at<=UTC_TIMESTAMP(6)
 ORDER BY expires_at,task_id LIMIT 100`)
	if err != nil {
		return storage(err)
	}
	defer rows.Close()
	var batch []d.Lease
	for rows.Next() {
		var l d.Lease
		if err = rows.Scan(&l.TaskID, &l.AttemptID, &l.WorkerID); err != nil {
			return storage(err)
		}
		batch = append(batch, l)
	}
	if err = rows.Err(); err != nil {
		return storage(err)
	}
	for _, l := range batch {
		err = s.schedule(ctx, func(t tx) error {
			a, now, e := t.assignment(ctx, l.TaskID, l.AttemptID, l.WorkerID, true)
			if errors.Is(e, d.ErrLeaseLost) {
				return nil
			}
			if e != nil {
				return e
			}
			return t.finish(ctx, a, now, true)
		})
		if err != nil {
			return err
		}
	}
	for range 100 {
		found := false
		err = s.schedule(ctx, func(t tx) error {
			var owner, id string
			e := t.QueryRowContext(ctx, `SELECT owner_id,id FROM tasks WHERE status='pending' AND deadline_at<=UTC_TIMESTAMP(6)
 ORDER BY deadline_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&owner, &id)
			if errors.Is(e, sql.ErrNoRows) {
				return nil
			}
			if e != nil {
				return storage(e)
			}
			found = true
			v, e := t.Lock(ctx, owner, id)
			if e != nil {
				return e
			}
			now, e := t.now(ctx)
			if e != nil {
				return e
			}
			if e = v.Transition(d.Failed, now); e != nil {
				return e
			}
			v.ErrorCode = "task_deadline_exceeded"
			if e = t.Update(ctx, v, d.Pending, v.Version-1); e != nil {
				return e
			}
			return t.emit(ctx, v, "TaskFailed", "", v.ErrorCode, now)
		})
		if err != nil || !found {
			return err
		}
	}
	return nil
}
