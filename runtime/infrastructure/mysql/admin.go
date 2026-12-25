package mysql

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

func (s *Store) readSnapshot(ctx context.Context, fn func(*sql.Tx, time.Time) error) error {
	tr, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return storage(err)
	}
	defer tr.Rollback()
	var observedAt time.Time
	if err := tr.QueryRowContext(ctx, "SELECT UTC_TIMESTAMP(6)").Scan(&observedAt); err != nil {
		return storage(err)
	}
	return fn(tr, observedAt.UTC())
}

func (s *Store) WorkerPoolSummary(ctx context.Context) (d.WorkerPoolSummary, error) {
	var out d.WorkerPoolSummary
	err := s.readSnapshot(ctx, func(tr *sql.Tx, observedAt time.Time) error {
		out.ObservedAt = observedAt
		rows, err := tr.QueryContext(ctx, `
SELECT w.status, w.last_heartbeat_at, COALESCE(l.active_leases, 0)
FROM workers w
LEFT JOIN (
	SELECT worker_id, COUNT(*) AS active_leases
	FROM task_leases
	WHERE expires_at > ?
	GROUP BY worker_id
) l ON l.worker_id = w.id`, observedAt)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()
		for rows.Next() {
			var (
				status        d.WorkerStatus
				lastHeartbeat time.Time
				leases        int
			)
			if err := rows.Scan(&status, &lastHeartbeat, &leases); err != nil {
				return storage(err)
			}
			out.Total++
			expired := !lastHeartbeat.UTC().Add(d.HeartbeatTTL).After(observedAt)
			if status == d.Offline || expired {
				out.Unavailable++
				continue
			}
			if status == d.Draining {
				out.Draining++
				continue
			}
			out.Active++
			if leases == 0 {
				out.Idle++
			} else {
				out.Busy++
			}
		}
		return storage(rows.Err())
	})
	return out, err
}

func (s *Store) ListWorkers(ctx context.Context, status d.WorkerStatus, agentType string, afterWorkerID string, limit int) (time.Time, []d.WorkerSummary, error) {
	var (
		observedAt time.Time
		workers    []d.WorkerSummary
	)
	err := s.readSnapshot(ctx, func(tr *sql.Tx, now time.Time) error {
		observedAt = now
		q := `
SELECT w.id, w.registration_id, w.status, w.registered_at, w.last_heartbeat_at, w.max_concurrency, COALESCE(l.active_leases, 0)
FROM workers w
LEFT JOIN (
	SELECT worker_id, COUNT(*) AS active_leases
	FROM task_leases
	WHERE expires_at > ?
	GROUP BY worker_id
) l ON l.worker_id = w.id
WHERE 1=1`
		args := []any{now}
		if status != "" {
			q += " AND w.status = ?"
			args = append(args, string(status))
		}
		if agentType != "" {
			q += " AND EXISTS (SELECT 1 FROM worker_capabilities c WHERE c.worker_id = w.id AND c.agent_type = ?)"
			args = append(args, agentType)
		}
		if afterWorkerID != "" {
			q += " AND w.id > ?"
			args = append(args, afterWorkerID)
		}
		q += " ORDER BY w.id ASC LIMIT ?"
		args = append(args, limit)

		rows, err := tr.QueryContext(ctx, q, args...)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()

		workers = []d.WorkerSummary{}
		ids := make([]string, 0)
		for rows.Next() {
			var w d.WorkerSummary
			if err := rows.Scan(
				&w.WorkerID,
				&w.RegistrationID,
				&w.Status,
				&w.RegisteredAt,
				&w.LastHeartbeatAt,
				&w.MaxConcurrency,
				&w.ActiveLeaseCount,
			); err != nil {
				return storage(err)
			}
			w.RegisteredAt = w.RegisteredAt.UTC()
			w.LastHeartbeatAt = w.LastHeartbeatAt.UTC()
			w.HeartbeatExpired = !w.LastHeartbeatAt.Add(d.HeartbeatTTL).After(now)
			w.Capabilities = []d.WorkerCapability{}
			workers = append(workers, w)
			ids = append(ids, w.WorkerID)
		}
		if err := rows.Err(); err != nil {
			return storage(err)
		}
		if len(ids) == 0 {
			return nil
		}
		capsByWorker, err := loadCapabilitiesBatch(ctx, tr, ids)
		if err != nil {
			return err
		}
		for i := range workers {
			if caps := capsByWorker[workers[i].WorkerID]; caps != nil {
				workers[i].Capabilities = caps
			}
		}
		return nil
	})
	return observedAt, workers, err
}

func loadCapabilitiesBatch(ctx context.Context, tr *sql.Tx, ids []string) (map[string][]d.WorkerCapability, error) {
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := tr.QueryContext(ctx,
		`SELECT worker_id, agent_type, agent_version, schema_version
		 FROM worker_capabilities
		 WHERE worker_id IN (`+placeholders+`)
		 ORDER BY worker_id, agent_type, agent_version, schema_version`,
		args...,
	)
	if err != nil {
		return nil, storage(err)
	}
	defer rows.Close()
	out := make(map[string][]d.WorkerCapability, len(ids))
	for rows.Next() {
		var (
			workerID string
			cap      d.WorkerCapability
		)
		if err := rows.Scan(&workerID, &cap.AgentType, &cap.AgentVersion, &cap.SchemaVersion); err != nil {
			return nil, storage(err)
		}
		out[workerID] = append(out[workerID], cap)
	}
	return out, storage(rows.Err())
}

func (s *Store) GetWorkerDetail(ctx context.Context, workerID string) (d.WorkerDetail, error) {
	var out d.WorkerDetail
	err := s.readSnapshot(ctx, func(tr *sql.Tx, observedAt time.Time) error {
		out.ObservedAt = observedAt
		var w d.WorkerSummary
		err := tr.QueryRowContext(ctx,
			`SELECT id, registration_id, status, registered_at, last_heartbeat_at, max_concurrency
			 FROM workers WHERE id = ?`,
			workerID,
		).Scan(&w.WorkerID, &w.RegistrationID, &w.Status, &w.RegisteredAt, &w.LastHeartbeatAt, &w.MaxConcurrency)
		if errors.Is(err, sql.ErrNoRows) {
			return d.ErrWorkerNotFound
		}
		if err != nil {
			return storage(err)
		}
		w.RegisteredAt = w.RegisteredAt.UTC()
		w.LastHeartbeatAt = w.LastHeartbeatAt.UTC()
		w.HeartbeatExpired = !w.LastHeartbeatAt.Add(d.HeartbeatTTL).After(observedAt)

		capsByWorker, err := loadCapabilitiesBatch(ctx, tr, []string{workerID})
		if err != nil {
			return err
		}
		w.Capabilities = capsByWorker[workerID]
		if w.Capabilities == nil {
			w.Capabilities = []d.WorkerCapability{}
		}

		rows, err := tr.QueryContext(ctx,
			`SELECT task_id, attempt_id, expires_at
			 FROM task_leases
			 WHERE worker_id = ? AND expires_at > ?
			 ORDER BY expires_at ASC, task_id ASC`,
			workerID, observedAt,
		)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()
		leases := []d.AdminLeaseSummary{}
		for rows.Next() {
			var l d.AdminLeaseSummary
			if err := rows.Scan(&l.TaskID, &l.AttemptID, &l.ExpiresAt); err != nil {
				return storage(err)
			}
			l.ExpiresAt = l.ExpiresAt.UTC()
			leases = append(leases, l)
		}
		if err := rows.Err(); err != nil {
			return storage(err)
		}
		w.ActiveLeaseCount = len(leases)
		out.Worker = w
		out.Leases = leases
		return nil
	})
	return out, err
}

func (s *Store) ListWorkerAttempts(ctx context.Context, workerID string, before *ports.WorkerAttemptCursor, limit int) ([]d.AdminAttemptSummary, error) {
	var out []d.AdminAttemptSummary
	err := s.readSnapshot(ctx, func(tr *sql.Tx, _ time.Time) error {
		var exists int
		err := tr.QueryRowContext(ctx, "SELECT 1 FROM workers WHERE id = ?", workerID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return d.ErrWorkerNotFound
		}
		if err != nil {
			return storage(err)
		}

		q := `SELECT task_id, id, attempt_number, status, created_at, run_id, started_at, finished_at, error_code
		      FROM task_attempts
		      WHERE worker_id = ?`
		args := []any{workerID}
		if before != nil {
			q += " AND (created_at < ? OR (created_at = ? AND id < ?))"
			args = append(args, before.CreatedAt.UTC(), before.CreatedAt.UTC(), before.AttemptID)
		}
		q += " ORDER BY created_at DESC, id DESC LIMIT ?"
		args = append(args, limit)

		rows, err := tr.QueryContext(ctx, q, args...)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()
		out = []d.AdminAttemptSummary{}
		for rows.Next() {
			var a d.AdminAttemptSummary
			if err := rows.Scan(
				&a.TaskID,
				&a.AttemptID,
				&a.AttemptNumber,
				&a.Status,
				&a.CreatedAt,
				&a.RunID,
				&a.StartedAt,
				&a.FinishedAt,
				&a.ErrorCode,
			); err != nil {
				return storage(err)
			}
			a.CreatedAt = a.CreatedAt.UTC()
			if a.StartedAt != nil {
				t := a.StartedAt.UTC()
				a.StartedAt = &t
			}
			if a.FinishedAt != nil {
				t := a.FinishedAt.UTC()
				a.FinishedAt = &t
			}
			out = append(out, a)
		}
		return storage(rows.Err())
	})
	return out, err
}

func (s *Store) ListWorkerHeartbeats(ctx context.Context, workerID string, before *ports.WorkerHeartbeatCursor, limit int, retention time.Duration) ([]ports.HeartbeatRecord, error) {
	if retention <= 0 {
		retention = 24 * time.Hour
	}
	var out []ports.HeartbeatRecord
	err := s.readSnapshot(ctx, func(tr *sql.Tx, observedAt time.Time) error {
		var exists int
		err := tr.QueryRowContext(ctx, "SELECT 1 FROM workers WHERE id = ?", workerID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return d.ErrWorkerNotFound
		}
		if err != nil {
			return storage(err)
		}

		cutoff := observedAt.Add(-retention)
		q := `SELECT id, received_at, registration_id, registered_at, status
		      FROM worker_heartbeats
		      WHERE worker_id = ? AND received_at >= ?`
		args := []any{workerID, cutoff}
		if before != nil {
			q += " AND (received_at < ? OR (received_at = ? AND id < ?))"
			args = append(args, before.ReceivedAt.UTC(), before.ReceivedAt.UTC(), before.SeqID)
		}
		q += " ORDER BY received_at DESC, id DESC LIMIT ?"
		args = append(args, limit)

		rows, err := tr.QueryContext(ctx, q, args...)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()
		out = []ports.HeartbeatRecord{}
		for rows.Next() {
			var rec ports.HeartbeatRecord
			if err := rows.Scan(
				&rec.SeqID,
				&rec.Sample.ReceivedAt,
				&rec.Sample.RegistrationID,
				&rec.Sample.RegisteredAt,
				&rec.Sample.Status,
			); err != nil {
				return storage(err)
			}
			rec.Sample.ReceivedAt = rec.Sample.ReceivedAt.UTC()
			rec.Sample.RegisteredAt = rec.Sample.RegisteredAt.UTC()
			out = append(out, rec)
		}
		return storage(rows.Err())
	})
	return out, err
}

func (s *Store) DrainWorker(ctx context.Context, workerID, expectedRegistrationID string) (d.DrainResult, error) {
	var out d.DrainResult
	err := s.schedule(ctx, func(t tx) error {
		var w d.Worker
		err := t.QueryRowContext(ctx,
			`SELECT id, registration_id, status, max_concurrency, registered_at, last_heartbeat_at
			 FROM workers WHERE id = ? FOR UPDATE`,
			workerID,
		).Scan(&w.ID, &w.RegistrationID, &w.Status, &w.MaxConcurrency, &w.RegisteredAt, &w.LastHeartbeatAt)
		if errors.Is(err, sql.ErrNoRows) {
			return d.ErrWorkerNotFound
		}
		if err != nil {
			return storage(err)
		}
		observedAt, err := t.now(ctx)
		if err != nil {
			return err
		}
		observedAt = observedAt.UTC()
		w.RegisteredAt = w.RegisteredAt.UTC()
		w.LastHeartbeatAt = w.LastHeartbeatAt.UTC()

		if w.RegistrationID != expectedRegistrationID {
			return d.ErrWorkerRegistrationChanged
		}
		if w.Status == d.Offline {
			return d.ErrWorkerOffline
		}
		if !w.LastHeartbeatAt.Add(d.HeartbeatTTL).After(observedAt) {
			return d.ErrWorkerHeartbeatExpired
		}

		changed := false
		if w.Status == d.Active {
			if _, err := t.ExecContext(ctx, "UPDATE workers SET status = 'draining' WHERE id = ?", workerID); err != nil {
				return storage(err)
			}
			w.Status = d.Draining
			changed = true
		}

		capsByWorker, err := loadCapabilitiesBatch(ctx, t.Tx, []string{workerID})
		if err != nil {
			return err
		}
		caps := capsByWorker[workerID]
		if caps == nil {
			caps = []d.WorkerCapability{}
		}
		var activeLeases int
		if err := t.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM task_leases WHERE worker_id = ? AND expires_at > ?",
			workerID, observedAt,
		).Scan(&activeLeases); err != nil {
			return storage(err)
		}

		out = d.DrainResult{
			ObservedAt: observedAt,
			Worker: d.WorkerSummary{
				WorkerID:         w.ID,
				RegistrationID:   w.RegistrationID,
				Status:           w.Status,
				RegisteredAt:     w.RegisteredAt,
				LastHeartbeatAt:  w.LastHeartbeatAt,
				HeartbeatExpired: false,
				MaxConcurrency:   w.MaxConcurrency,
				ActiveLeaseCount: activeLeases,
				Capabilities:     caps,
			},
			Changed: changed,
		}
		return nil
	})
	return out, err
}
