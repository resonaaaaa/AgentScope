package mysql

import (
	"context"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

const columns = `SELECT t.id,t.owner_id,t.agent_type,t.agent_version,t.schema_version,t.priority,t.max_attempts,t.timeout_seconds,t.deadline_at,
 t.status,t.version,t.fencing_token,t.attempt_count,IFNULL(t.error_code,''),t.current_attempt_id,t.created_at,t.updated_at,t.started_at,t.finished_at`
const detail = columns + `,COALESCE(t.input,p.input),COALESCE(t.config,p.config) FROM tasks t LEFT JOIN task_payloads p ON t.id=p.task_id WHERE t.owner_id=? AND t.id=?`

func scan(row interface{ Scan(...any) error }, full bool) (d.Task, error) {
	var v d.Task
	dest := []any{&v.ID, &v.OwnerID, &v.AgentType, &v.AgentVersion, &v.SchemaVersion, &v.Policy.Priority, &v.Policy.MaxAttempts, &v.Policy.TimeoutSeconds, &v.Policy.Deadline, &v.Status, &v.Version, &v.FencingToken, &v.AttemptCount, &v.ErrorCode, &v.CurrentAttemptID, &v.CreatedAt, &v.UpdatedAt, &v.StartedAt, &v.FinishedAt}
	var input, config []byte
	if full {
		dest = append(dest, &input, &config)
	}
	if err := row.Scan(dest...); err != nil {
		return v, storage(err)
	}
	if full && (input == nil || config == nil) {
		return d.Task{}, d.ErrInternal
	}
	v.Input = input
	v.Config = config
	return v, nil
}

// CheckOwner avoids loading a potentially large payload on history requests.
func (s *Store) CheckOwner(ctx context.Context, owner, id string) error {
	var one int
	return storage(s.db.QueryRowContext(ctx, "SELECT 1 FROM tasks WHERE owner_id=? AND id=?", owner, id).Scan(&one))
}

func (s *Store) Get(ctx context.Context, owner, id string) (d.Task, error) {
	return scan(s.db.QueryRowContext(ctx, detail, owner, id), true)
}

func (t tx) Lock(ctx context.Context, owner, id string) (d.Task, error) {
	return scan(t.QueryRowContext(ctx, detail+" FOR UPDATE", owner, id), true)
}

func (s *Store) List(ctx context.Context, owner string, status d.TaskStatus, before *ports.Cursor, limit int) ([]d.Task, error) {
	q := columns + " FROM tasks t WHERE t.owner_id=?"
	args := []any{owner}
	if status != "" {
		q += " AND t.status=?"
		args = append(args, status)
	}
	if before != nil {
		q += " AND (t.created_at<? OR (t.created_at=? AND t.id<?))"
		args = append(args, before.CreatedAt, before.CreatedAt, before.ID)
	}
	rows, err := s.db.QueryContext(ctx, q+" ORDER BY t.created_at DESC,t.id DESC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, storage(err)
	}
	defer rows.Close()
	out := []d.Task{}
	for rows.Next() {
		v, err := scan(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, storage(rows.Err())
}

func (s *Store) Events(ctx context.Context, owner, id string, after uint64, limit int) ([]d.TaskEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.id,e.task_id,e.sequence,e.event_type,e.payload,e.created_at
 FROM task_events e JOIN tasks t ON t.id=e.task_id WHERE t.owner_id=? AND e.task_id=? AND e.sequence>? ORDER BY e.sequence LIMIT ?`, owner, id, after, limit)
	if err != nil {
		return nil, storage(err)
	}
	defer rows.Close()
	out := []d.TaskEvent{}
	for rows.Next() {
		var e d.TaskEvent
		var raw []byte
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Sequence, &e.Type, &raw, &e.CreatedAt); err != nil {
			return nil, storage(err)
		}
		e.Payload = raw
		out = append(out, e)
	}
	return out, storage(rows.Err())
}

func (s *Store) Attempts(ctx context.Context, owner, id string) ([]d.Attempt, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id,a.task_id,a.worker_id,a.run_id,IFNULL(a.resume_checkpoint_id,''),a.attempt_number,a.fencing_token,a.status,a.created_at,a.started_at,a.finished_at,a.error_code,a.error_message
 FROM task_attempts a JOIN tasks t ON t.id=a.task_id WHERE t.owner_id=? AND a.task_id=? ORDER BY a.attempt_number`, owner, id)
	if err != nil {
		return nil, storage(err)
	}
	defer rows.Close()
	out := []d.Attempt{}
	for rows.Next() {
		var a d.Attempt
		if err := rows.Scan(&a.ID, &a.TaskID, &a.WorkerID, &a.RunID, &a.ResumeCheckpointID, &a.Number, &a.FencingToken, &a.Status, &a.CreatedAt, &a.StartedAt, &a.FinishedAt, &a.ErrorCode, &a.ErrorMessage); err != nil {
			return nil, storage(err)
		}
		out = append(out, a)
	}
	return out, storage(rows.Err())
}
