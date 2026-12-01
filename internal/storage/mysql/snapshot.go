package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/resonaaaaa/AgentScope/recording"
)

// Snapshot reads one consistent Run and its sequence-ordered events.
// Incomplete recordings are returned for inspection with their original status.
func (r *Recorder) Snapshot(ctx context.Context, runID string) (recording.Run, []recording.ExecutionEvent, error) {
	if ctx == nil {
		return recording.Run{}, nil, errors.New("snapshot context is nil")
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return recording.Run{}, nil, err
	}
	defer tx.Rollback()
	run, err := readRun(ctx, tx, runID, false)
	if err != nil {
		return recording.Run{}, nil, err
	}
	events, err := readEvents(ctx, tx, runID)
	if err != nil {
		return recording.Run{}, nil, err
	}
	if err := validateSnapshot(run, events); err != nil {
		return recording.Run{}, nil, fmt.Errorf("%w: %w", recording.ErrInvalidRecording, err)
	}
	if err := tx.Commit(); err != nil {
		return recording.Run{}, nil, err
	}
	return run, events, nil
}

// readEvents reads all events for a run in sequence order. It does not validate the events or their payloads.
func readEvents(ctx context.Context, tx *sql.Tx, runID string) ([]recording.ExecutionEvent, error) {
	rows, err := tx.QueryContext(ctx, "SELECT `sequence`, kind, call_id, CAST(at AS CHAR), payload_bytes, payload = CAST(CONVERT(payload_bytes USING utf8mb4) AS JSON) FROM execution_events WHERE run_id = ? ORDER BY `sequence`", runID)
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

// validateSnapshot checks that the run and events are consistent with each other. It returns an error if the snapshot is invalid.
func validateSnapshot(run recording.Run, events []recording.ExecutionEvent) error {
	if len(events) == 0 || uint64(len(events)) != run.LastSequence || events[0].Kind != recording.EventRunStarted || !events[0].At.Equal(run.StartedAt) {
		return errors.New("missing run start or events")
	}
	last := events[len(events)-1]
	if run.FinishedAt == nil {
		if run.Status != recording.RunRunning || last.Kind == recording.EventRunFinished || run.RecordingStatus == recording.RecordingComplete {
			return errors.New("unfinished run has terminal state or event")
		}
	} else {
		if run.Status == recording.RunRunning || run.RecordingStatus == recording.RecordingPending || last.Kind != recording.EventRunFinished || !last.At.Equal(*run.FinishedAt) {
			return errors.New("final run state does not match its finish event")
		}
		wantError := run.Error
		if wantError == nil && run.Output == nil {
			wantError = run.RecordingError
		}
		if !reflect.DeepEqual(run.Output, last.Output) || !reflect.DeepEqual(wantError, last.Error) {
			return errors.New("final run payload does not match its finish event")
		}
	}
	calls := make(map[string]recording.ExecutionEvent)
	pending := 0
	for i, event := range events {
		if event.Sequence != uint64(i+1) || event.RunID != run.ID {
			return fmt.Errorf("invalid event sequence at position %d", i+1)
		}
		if err := event.Validate(); err != nil {
			return fmt.Errorf("invalid event at sequence %d: %w", event.Sequence, err)
		}
		switch event.Kind {
		case recording.EventRunStarted:
			if i != 0 {
				return errors.New("unexpected run start event")
			}
		case recording.EventRunFinished:
			if i != len(events)-1 {
				return errors.New("unexpected run finish event")
			}
		case recording.EventModelCallStarted, recording.EventToolCallStarted:
			if _, exists := calls[event.CallID]; exists {
				return fmt.Errorf("reused call ID at sequence %d", event.Sequence)
			}
			calls[event.CallID] = event
			pending++
		case recording.EventModelCallFinished, recording.EventToolCallFinished:
			start := calls[event.CallID]
			if !matchesStart(start.Kind, start.ToolName, event) {
				return fmt.Errorf("unpaired finished call at sequence %d", event.Sequence)
			}
			calls[event.CallID] = event
			pending--
		}
	}
	if run.RecordingStatus == recording.RecordingComplete && pending != 0 {
		return errors.New("complete recording has unfinished calls")
	}
	return nil
}
