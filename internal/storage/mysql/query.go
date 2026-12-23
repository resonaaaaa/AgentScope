package mysql

import (
	"context"
	"database/sql"
	"github.com/resonaaaaa/AgentScope/storage/query"
	"time"
)

func (s *SDKStore) ListRuns(ctx context.Context, f query.Filter) (query.Page, error) {
	var page query.Page
	if err := f.Validate(); err != nil {
		return page, err
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	q := "SELECT run_id,agent_type,agent_version,status,started_ns,finished_ns,complete,last_sequence FROM sdk_runs WHERE TRUE"
	var args []any
	if f.AgentType != "" {
		q += " AND agent_type=?"
		args = append(args, f.AgentType)
	}
	if f.Status != "" {
		q += " AND status=?"
		args = append(args, f.Status)
	}
	if !f.From.IsZero() {
		q += " AND started_ns>=?"
		args = append(args, f.From.UnixNano())
	}
	if !f.Until.IsZero() {
		q += " AND started_ns<?"
		args = append(args, f.Until.UnixNano())
	}
	if c := f.Before; c != nil {
		q += " AND (started_ns<? OR (started_ns=? AND run_id<?))"
		args = append(args, c.StartedAt.UnixNano(), c.StartedAt.UnixNano(), c.RunID)
	}
	rows, err := s.db.QueryContext(ctx, q+" ORDER BY started_ns DESC,run_id DESC LIMIT ?", append(args, f.Limit+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Runs) == f.Limit {
			c := page.Runs[f.Limit-1].Cursor
			page.Next = &c
			break
		}
		var v query.Summary
		var start int64
		var end sql.NullInt64
		if err = rows.Scan(&v.RunID, &v.AgentType, &v.AgentVersion, &v.Status, &start, &end, &v.Complete, &v.LastSequence); err != nil {
			return query.Page{}, err
		}
		v.StartedAt = time.Unix(0, start).UTC()
		if end.Valid {
			at := time.Unix(0, end.Int64).UTC()
			v.FinishedAt = &at
		}
		page.Runs = append(page.Runs, v)
	}
	return page, rows.Err()
}
