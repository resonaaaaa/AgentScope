package mysql

import (
	"context"
	"database/sql"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func (s *Store) CheckMySQLHealth(ctx context.Context) d.ComponentHealth {
	checked := time.Now().UTC().Truncate(time.Microsecond)
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.db.PingContext(cctx); err != nil {
		return d.ComponentHealth{
			Status:     "unhealthy",
			CheckedAt:  checked,
			ReasonCode: "mysql_unreachable",
		}
	}
	rows, err := s.db.QueryContext(cctx, "SELECT o.claim_token,t.traceparent,a.resumed_at FROM outbox_events o, tasks t, task_attempts a LIMIT 0")
	if err != nil {
		return d.ComponentHealth{
			Status:     "unhealthy",
			CheckedAt:  checked,
			ReasonCode: "schema_incompatible",
		}
	}
	_ = rows.Close()
	return d.ComponentHealth{
		Status:    "healthy",
		CheckedAt: checked,
	}
}

func (s *Store) GetObservabilitySnapshot(ctx context.Context) (d.ObservabilitySnapshot, error) {
	var out d.ObservabilitySnapshot
	out.Scope = "deployment"
	err := s.readSnapshot(ctx, func(tr *sql.Tx, observedAt time.Time) error {
		out.ObservedAt = observedAt

		// 1. Worker pool capacity snapshot: only online active workers contribute to utilization denominator.
		wp := d.WorkerPoolCapacitySnapshot{Available: true}
		wRows, err := tr.QueryContext(ctx, `
SELECT w.status, w.last_heartbeat_at, w.max_concurrency, COALESCE(l.active_leases, 0)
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
		defer wRows.Close()
		for wRows.Next() {
			var (
				status        d.WorkerStatus
				lastHeartbeat time.Time
				maxConc       int
				leases        int
			)
			if err := wRows.Scan(&status, &lastHeartbeat, &maxConc, &leases); err != nil {
				return storage(err)
			}
			expired := !lastHeartbeat.UTC().Add(d.HeartbeatTTL).After(observedAt)
			if status == d.Offline || expired {
				wp.UnavailableWorkers++
				continue
			}
			if status == d.Draining {
				wp.DrainingWorkers++
				continue
			}
			wp.ActiveWorkers++
			wp.TotalSlots += maxConc
			wp.UsedSlots += leases
		}
		if err := wRows.Err(); err != nil {
			return storage(err)
		}
		if wp.TotalSlots > 0 {
			u := float64(wp.UsedSlots) / float64(wp.TotalSlots)
			wp.Utilization = &u
		}
		out.WorkerPool = wp

		// 2. Outbox grouped backlog snapshot under the same observedAt clock.
		ob := d.OutboxBacklogSnapshot{Available: true}
		oRows, err := tr.QueryContext(ctx, `
SELECT status, COUNT(*)
FROM outbox_events
WHERE status <> 'delivered'
GROUP BY status`)
		if err != nil {
			return storage(err)
		}
		defer oRows.Close()
		for oRows.Next() {
			var (
				st  string
				cnt int64
			)
			if err := oRows.Scan(&st, &cnt); err != nil {
				return storage(err)
			}
			switch st {
			case "pending":
				ob.Pending = cnt
			case "claimed":
				ob.Claimed = cnt
			case "failed":
				ob.Failed = cnt
			}
			ob.UndeliveredTotal += cnt
		}
		if err := oRows.Err(); err != nil {
			return storage(err)
		}
		var oldestAge float64
		err = tr.QueryRowContext(ctx, `
SELECT COALESCE(GREATEST(TIMESTAMPDIFF(MICROSECOND, MIN(created_at), ?) / 1000000, 0), 0)
FROM outbox_events
WHERE status <> 'delivered'`, observedAt).Scan(&oldestAge)
		if err != nil {
			return storage(err)
		}
		ob.OldestPendingAgeSeconds = &oldestAge
		out.Outbox = ob
		return nil
	})
	return out, err
}
