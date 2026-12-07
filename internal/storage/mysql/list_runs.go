package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/runquery"
)

var _ runquery.RunLister = (*Recorder)(nil)

func (r *Recorder) ListRuns(ctx context.Context, filter runquery.RunFilter) (runquery.RunPage, error) {
	if ctx == nil {
		return runquery.RunPage{}, errors.New("list runs requires a context")
	}
	if err := filter.Validate(); err != nil {
		return runquery.RunPage{}, err
	}
	var query strings.Builder
	query.WriteString(`SELECT id, agent_type, agent_version, status, recording_status,
 CAST(started_at AS CHAR), CAST(finished_at AS CHAR) FROM runs WHERE 1=1`)
	var args []any
	add := func(clause string, values ...any) { query.WriteString(clause); args = append(args, values...) }
	if filter.AgentType != "" {
		add(" AND agent_type = ?", filter.AgentType)
	}
	if filter.Status != "" {
		add(" AND status = ?", filter.Status)
	}
	if filter.RecordingStatus != "" {
		add(" AND recording_status = ?", filter.RecordingStatus)
	}
	if filter.StartedAtFrom != nil {
		add(" AND started_at >= ?", runquery.CeilMicrosecond(*filter.StartedAtFrom).Format(timestampLayout))
	}
	if filter.StartedAtTo != nil {
		add(" AND started_at < ?", runquery.CeilMicrosecond(*filter.StartedAtTo).Format(timestampLayout))
	}
	if cursor := filter.Cursor; cursor != nil {
		at := storageTime(cursor.StartedAt).Format(timestampLayout)
		add(" AND (started_at < ? OR (started_at = ? AND id < ?))", at, at, cursor.ID)
	}
	add(" ORDER BY started_at DESC, id DESC LIMIT ?", filter.Limit+1)
	rows, err := r.db.QueryContext(ctx, query.String(), args...)
	if err != nil {
		return runquery.RunPage{}, fmt.Errorf("list runs: %w", err)
	}
	defer rows.Close()
	page := runquery.RunPage{Runs: make([]recording.RunSummary, 0, filter.Limit+1)}
	for rows.Next() {
		var result recording.RunSummary
		var start string
		var finish sql.NullString
		if err := rows.Scan(&result.ID, &result.AgentType, &result.AgentVersion, &result.Status, &result.RecordingStatus, &start, &finish); err != nil {
			return runquery.RunPage{}, err
		}
		result.StartedAt, err = time.Parse("2006-01-02 15:04:05", start)
		if err != nil {
			return runquery.RunPage{}, fmt.Errorf("%w: invalid listed run start time", recording.ErrInvalidRecording)
		}
		if finish.Valid {
			at, err := time.Parse("2006-01-02 15:04:05", finish.String)
			if err != nil {
				return runquery.RunPage{}, fmt.Errorf("%w: invalid listed run finish time", recording.ErrInvalidRecording)
			}
			result.FinishedAt = &at
		}
		page.Runs = append(page.Runs, result)
	}
	if err := rows.Err(); err != nil {
		return runquery.RunPage{}, err
	}
	if len(page.Runs) > filter.Limit {
		page.Runs = page.Runs[:filter.Limit]
		last := page.Runs[len(page.Runs)-1]
		page.NextCursor = &runquery.RunCursor{StartedAt: last.StartedAt, ID: last.ID}
	}
	return page, nil
}
