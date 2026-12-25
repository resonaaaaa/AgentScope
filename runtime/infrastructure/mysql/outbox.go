package mysql

import (
	"context"
	"errors"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

var ErrStaleClaim = errors.New("outbox claim expired or replaced")

// Only the head of each task's undelivered sequence may be claimed. An expired
// claim is eligible again at available_at. No database locks span Publish.
func (s *Store) ClaimEvents(ctx context.Context, limit int) ([]d.OutboxEvent, error) {
	if limit < 1 || limit > 100 {
		return nil, d.ErrInvalidTaskInput
	}
	var batch []d.OutboxEvent
	err := s.schedule(ctx, func(t tx) error {
		rows, err := t.QueryContext(ctx, `SELECT o.id,o.attempts,e.id,e.task_id,e.sequence,e.event_type,e.payload,e.created_at
 FROM outbox_events o JOIN task_events e ON e.id=o.event_id
 WHERE o.status IN ('pending','claimed','failed') AND o.available_at<=UTC_TIMESTAMP(6)
 AND NOT EXISTS (SELECT 1 FROM task_events p JOIN outbox_events prior ON prior.event_id=p.id
 WHERE p.task_id=e.task_id AND p.sequence<e.sequence AND prior.status<>'delivered')
 ORDER BY o.available_at,o.id LIMIT ? FOR UPDATE OF o SKIP LOCKED`, limit)
		if err != nil {
			return storage(err)
		}
		defer rows.Close()
		for rows.Next() {
			var event d.OutboxEvent
			var raw []byte
			if err = rows.Scan(&event.OutboxID, &event.Attempts, &event.ID, &event.TaskID, &event.Sequence, &event.Type, &raw, &event.CreatedAt); err != nil {
				return storage(err)
			}
			event.Payload = raw
			event.Attempts++
			event.ClaimToken = d.NewID()
			batch = append(batch, event)
		}
		if err = rows.Err(); err != nil {
			return storage(err)
		}
		for _, e := range batch {
			_, err = t.ExecContext(ctx, `UPDATE outbox_events SET status='claimed',claim_token=?,claimed_at=UTC_TIMESTAMP(6),
 available_at=UTC_TIMESTAMP(6)+INTERVAL 30 SECOND,attempts=attempts+1 WHERE id=?`, e.ClaimToken, e.OutboxID)
			if err != nil {
				return storage(err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return batch, nil
}

func (s *Store) SettleEvent(ctx context.Context, e d.OutboxEvent, delivered bool) error {
	_, _, err := s.SettleEventWithLag(ctx, e, delivered)
	return err
}

func (s *Store) SettleEventWithLag(ctx context.Context, e d.OutboxEvent, delivered bool) (float64, bool, error) {
	const guard = " WHERE id=? AND status='claimed' AND claim_token=? AND available_at>UTC_TIMESTAMP(6)"
	if !delivered {
		// Store a bounded classification; publisher errors can contain secrets.
		query := `UPDATE outbox_events SET status=IF(attempts>=5,'failed','pending'),claim_token=NULL,last_error='publish_failed',
 available_at=TIMESTAMPADD(SECOND,LEAST(300,1 << LEAST(attempts-1,9)),UTC_TIMESTAMP(6))`
		res, err := s.db.ExecContext(ctx, query+guard, e.OutboxID, e.ClaimToken)
		if err != nil {
			return 0, false, storage(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, false, storage(err)
		}
		if n != 1 {
			return 0, false, ErrStaleClaim
		}
		return 0, false, nil
	}

	var lagSeconds float64
	err := s.schedule(ctx, func(t tx) error {
		res, err := t.ExecContext(ctx,
			"UPDATE outbox_events SET status='delivered',published_at=UTC_TIMESTAMP(6),claim_token=NULL,last_error=NULL"+guard,
			e.OutboxID, e.ClaimToken,
		)
		if err != nil {
			return storage(err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return storage(err)
		}
		if n != 1 {
			return ErrStaleClaim
		}
		var lag float64
		err = t.QueryRowContext(ctx,
			"SELECT GREATEST(TIMESTAMPDIFF(MICROSECOND, created_at, published_at)/1000000, 0) FROM outbox_events WHERE id=?",
			e.OutboxID,
		).Scan(&lag)
		if err != nil {
			return storage(err)
		}
		lagSeconds = lag
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return lagSeconds, true, nil
}

func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT o.claim_token,t.traceparent,a.resumed_at FROM outbox_events o, tasks t, task_attempts a LIMIT 0")
	if err != nil {
		return err
	}
	return rows.Close()
}
