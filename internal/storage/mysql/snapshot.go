package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"time"

	"github.com/resonaaaaa/AgentScope/recording"
)

// Snapshot reads one consistent Run and its sequence-ordered events.
// Incomplete recordings are returned for inspection with their original status.
func (r *Recorder) Snapshot(ctx context.Context, runID string) (recording.Snapshot, error) {
	if ctx == nil {
		return recording.Snapshot{}, errors.New("snapshot context is nil")
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return recording.Snapshot{}, err
	}
	defer tx.Rollback()
	run, err := readRun(ctx, tx, runID, false)
	if err != nil {
		return recording.Snapshot{}, err
	}
	events, err := readEvents(ctx, tx, runID)
	if err != nil {
		return recording.Snapshot{}, err
	}
	snapshot := recording.Snapshot{Run: run, Events: events}
	if run.LastSequence != uint64(len(events)) {
		return recording.Snapshot{}, fmt.Errorf("%w: last sequence does not match event count", recording.ErrInvalidRecording)
	}
	if err := snapshot.Validate(); err != nil {
		return recording.Snapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return recording.Snapshot{}, err
	}
	return snapshot, nil
}

// readEvents reads all events for a run in sequence order. It does not validate the events or their payloads.
func readEvents(ctx context.Context, tx *sql.Tx, runID string) ([]recording.ExecutionEvent, error) {
	rows, err := tx.QueryContext(ctx, "SELECT `sequence`, kind, call_id, CAST(at AS CHAR), payload_bytes, "+
		"CASE WHEN JSON_VALID(CONVERT(payload_bytes USING utf8mb4)) THEN payload = CAST(CONVERT(payload_bytes USING utf8mb4) AS JSON) ELSE FALSE END "+
		"FROM execution_events WHERE run_id = ? ORDER BY `sequence`", runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []recording.ExecutionEvent
	for rows.Next() {
		event := recording.ExecutionEvent{RunID: runID}
		var callID sql.NullString
		var at string
		var data []byte
		var payloadMatches bool
		if err := rows.Scan(&event.Sequence, &event.Kind, &callID, &at, &data, &payloadMatches); err != nil {
			return nil, err
		}
		if !payloadMatches {
			return nil, fmt.Errorf("%w: payloads differ at sequence %d", recording.ErrInvalidRecording, event.Sequence)
		}
		event.CallID = callID.String
		event.At, err = time.Parse("2006-01-02 15:04:05", at)
		if err != nil {
			return nil, fmt.Errorf("%w: parse event time: %w", recording.ErrInvalidRecording, err)
		}
		var payload eventPayload
		if err := json.Unmarshal(data, &payload); err != nil {
			return nil, fmt.Errorf("%w: decode event payload: %w", recording.ErrInvalidRecording, err)
		}
		event.ModelInput, event.ModelOutput = payload.ModelInput, payload.ModelOutput
		event.ToolName, event.ToolInput, event.ToolOutput = payload.ToolName, payload.ToolInput, payload.ToolOutput
		event.Output, event.Error = payload.Output, payload.Error
		events = append(events, event)
	}
	return events, rows.Err()
}
