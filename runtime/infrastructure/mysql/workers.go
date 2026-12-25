package mysql

import (
	"context"
	"database/sql"
	"errors"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
)

func (s *Store) schedule(ctx context.Context, fn func(tx) error) error {
	return s.WithinTx(ctx, func(repo ports.Tx) error { return fn(repo.(tx)) })
}

func (t tx) now(ctx context.Context) (time.Time, error) {
	var now time.Time
	err := t.QueryRowContext(ctx, "SELECT UTC_TIMESTAMP(6)").Scan(&now)
	return now, storage(err)
}

func (t tx) worker(ctx context.Context, id string) (d.Worker, error) {
	var w d.Worker
	err := t.QueryRowContext(ctx, `SELECT id,registration_id,status,max_concurrency,registered_at,last_heartbeat_at FROM workers WHERE id=? FOR UPDATE`, id).Scan(&w.ID, &w.RegistrationID, &w.Status, &w.MaxConcurrency, &w.RegisteredAt, &w.LastHeartbeatAt)
	if errors.Is(err, sql.ErrNoRows) {
		return w, d.ErrWorkerUnavailable
	}
	return w, storage(err)
}

func (s *Store) Register(ctx context.Context, id string, r d.Registration) (w d.Worker, err error) {
	err = s.schedule(ctx, func(t tx) error {
		regID := d.NewID()
		_, e := t.ExecContext(ctx, `INSERT INTO workers(id,registration_id,status,max_concurrency,registered_at,last_heartbeat_at)
 VALUES(?,?,'active',?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6)) ON DUPLICATE KEY UPDATE
 registration_id=?,status='active',max_concurrency=?,registered_at=UTC_TIMESTAMP(6),last_heartbeat_at=UTC_TIMESTAMP(6)`, id, regID, r.MaxConcurrency, regID, r.MaxConcurrency)
		if e != nil {
			return storage(e)
		}
		if _, e = t.ExecContext(ctx, "DELETE FROM worker_capabilities WHERE worker_id=?", id); e != nil {
			return storage(e)
		}
		for _, c := range r.Capabilities {
			if _, e = t.ExecContext(ctx, "INSERT INTO worker_capabilities(worker_id,agent_type,agent_version,schema_version) VALUES(?,?,?,?)", id, c.AgentType, c.AgentVersion, c.SchemaVersion); e != nil {
				return storage(e)
			}
		}
		w, e = t.worker(ctx, id)
		w.Capabilities = r.Capabilities
		return e
	})
	return
}

func (s *Store) Touch(ctx context.Context, id string, drain bool) (w d.Worker, err error) {
	err = s.schedule(ctx, func(t tx) error {
		current, e := t.worker(ctx, id)
		if e != nil {
			return e
		}
		if current.Status == d.Offline {
			return d.ErrWorkerUnavailable
		}
		if drain {
			current.Status = d.Draining
		}
		if _, e = t.ExecContext(ctx, "UPDATE workers SET status=?,last_heartbeat_at=UTC_TIMESTAMP(6) WHERE id=?", current.Status, id); e != nil {
			return storage(e)
		}
		return t.loadWorker(ctx, id, &w)
	})
	if err == nil && !drain && s.heartbeats != nil {
		s.heartbeats.enqueue(heartbeatEvent{
			workerID:       w.ID,
			registrationID: w.RegistrationID,
			registeredAt:   w.RegisteredAt.UTC(),
			status:         w.Status,
			receivedAt:     w.LastHeartbeatAt.UTC(),
		})
	}
	return
}

func (s *Store) Worker(ctx context.Context, id string) (w d.Worker, err error) {
	err = s.schedule(ctx, func(t tx) error { return t.loadWorker(ctx, id, &w) })
	return
}

func (t tx) loadWorker(ctx context.Context, id string, w *d.Worker) error {
	var e error
	*w, e = t.worker(ctx, id)
	if e != nil {
		return e
	}
	rows, e := t.QueryContext(ctx, "SELECT agent_type,agent_version,schema_version FROM worker_capabilities WHERE worker_id=? ORDER BY agent_type,agent_version,schema_version", id)
	if e != nil {
		return storage(e)
	}
	defer rows.Close()
	for rows.Next() {
		var c d.WorkerCapability
		if e = rows.Scan(&c.AgentType, &c.AgentVersion, &c.SchemaVersion); e != nil {
			return storage(e)
		}
		w.Capabilities = append(w.Capabilities, c)
	}
	return storage(rows.Err())
}

func (s *Store) MarkOffline(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE workers SET status='offline' WHERE status IN ('active','draining') AND last_heartbeat_at<=TIMESTAMPADD(SECOND,-?,UTC_TIMESTAMP(6))", int(d.HeartbeatTTL/time.Second))
	return storage(err)
}
