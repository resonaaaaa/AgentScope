package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

// Recorder stores runs and events in MySQL. The caller owns the database pool.
type Recorder struct {
	db *sql.DB
}

var _ recording.Recorder = (*Recorder)(nil)

// NewRecorder uses a pool whose database has the recording migration applied.
func NewRecorder(db *sql.DB) (*Recorder, error) {
	if db == nil {
		return nil, errors.New("MySQL database is nil")
	}
	return &Recorder{db: db}, nil
}

const timestampLayout = "2006-01-02 15:04:05.000000"

func storageTime(at time.Time) time.Time {
	return at.UTC().Truncate(time.Microsecond)
}

func validName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name
}

// StartRun creates the run and its initial event in a single transaction.
func (r *Recorder) StartRun(ctx context.Context, run recording.Run) error {
	if ctx == nil {
		return errors.New("run context is nil")
	}
	if !validName(run.ID) || len(run.ID) > 255 || !validName(run.AgentType) || !validName(run.AgentVersion) {
		return errors.New("invalid run ID, agent type, or agent version")
	}
	var config any
	if len(run.Config) != 0 {
		if !json.Valid(run.Config) {
			return errors.New("invalid run config JSON")
		}
		config = string(run.Config)
	}
	if run.StartedAt.IsZero() {
		run.StartedAt = time.Now()
	}
	run.StartedAt = storageTime(run.StartedAt)
	// Pack the initial event before starting the transaction to avoid holding a lock while encoding.
	event, err := packEvent(recording.ExecutionEvent{
		RunID: run.ID, Sequence: 1, Kind: recording.EventRunStarted, At: run.StartedAt,
	})
	if err != nil {
		return err
	}
	return r.writeConfirmed(ctx, func() (*storedEvent, error) {
		return event, r.startOnce(ctx, run, config, event)
	})
}

func (r *Recorder) startOnce(ctx context.Context, run recording.Run, config any, event *storedEvent) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin run creation: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO runs
		(id, agent_type, agent_version, input, config, status, recording_status, started_at, last_sequence)
		VALUES (?, ?, ?, ?, ?, 'running', 'pending', ?, 1)`,
		run.ID, run.AgentType, run.AgentVersion, run.Input, config, run.StartedAt.Format(timestampLayout)); err != nil {
		return fmt.Errorf("insert run: %w", err)
	}
	// Insert the initial event after creating the run to ensure that the run exists.
	if err := event.insert(ctx, tx); err != nil {
		return fmt.Errorf("insert run start: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit run creation: %w", err)
	}
	return nil
}

// FinishRun commits the final status and RunFinished event together.
func (r *Recorder) FinishRun(ctx context.Context, runID string, output *agentscope.Message, runErr error) error {
	if ctx == nil {
		return errors.New("run context is nil")
	}
	var next recording.Run
	var fixed *storedEvent
	var values []any
	err := r.writeConfirmed(ctx, func() (*storedEvent, error) {
		err := r.finishOnce(ctx, runID, output, runErr, &next, &fixed, &values)
		return fixed, err
	})
	if err != nil {
		return err
	}
	if next.RecordingStatus == recording.RecordingFailed {
		return &recording.WriteError{Stage: "incomplete", Cause: errors.New("run recording is incomplete")}
	}
	return nil
}

func (r *Recorder) finishOnce(ctx context.Context, runID string, output *agentscope.Message, runErr error, next *recording.Run, fixed **storedEvent, values *[]any) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin run finalization: %w", err)
	}
	defer tx.Rollback()
	run, err := readRun(ctx, tx, runID, true)
	if err != nil {
		return err
	}
	if run.FinishedAt != nil {
		if *fixed != nil {
			return ErrSequenceConflict
		}
		return errors.New("run already finished")
	}
	if *fixed == nil {
		var pending bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM execution_events WHERE run_id = ? AND call_id IS NOT NULL
			GROUP BY call_id HAVING COUNT(*) <> 2)`, runID).Scan(&pending); err != nil {
			return fmt.Errorf("check pending calls: %w", err)
		}
		finalized, finished, err := recording.FinalizeRun(run, run.LastSequence+1, storageTime(time.Now()), pending, output, runErr)
		if err != nil {
			return err
		}
		event, err := packEvent(finished)
		if err != nil {
			return err
		}
		// FinalizeRun and packEvent already validated the output and error payloads.
		encoded, err := encodeRunResults(finalized)
		if err != nil {
			return err
		}
		*next = finalized
		*fixed = event
		*values = encoded
	} else if (*fixed).sequence != run.LastSequence+1 {
		return ErrSequenceConflict
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET status = ?, recording_status = ?, output = ?,
		run_error = ?, recording_error = ?, finished_at = ?, last_sequence = ? WHERE id = ?`,
		(*next).Status, (*next).RecordingStatus, (*values)[0], (*values)[1], (*values)[2], (*next).FinishedAt.Format(timestampLayout), (*fixed).sequence, runID); err != nil {
		return fmt.Errorf("update final run: %w", err)
	}
	if err := (*fixed).insert(ctx, tx); err != nil {
		return fmt.Errorf("insert run finish: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit run finish: %w", err)
	}
	return nil
}

// encodeRunResults marshals the nullable JSON result fields for a finalized Run.
func encodeRunResults(run recording.Run) ([]any, error) {
	fields := []any{run.Output, run.Error, run.RecordingError}
	values := make([]any, len(fields))
	for i, field := range fields {
		data, err := json.Marshal(field)
		if err != nil {
			return nil, err
		}
		if string(data) != "null" {
			values[i] = string(data)
		}
	}
	return values, nil
}

func readRun(ctx context.Context, tx *sql.Tx, id string, lock bool) (recording.Run, error) {
	query := `SELECT id, agent_type, agent_version, input, config, status, recording_status,
		output, run_error, recording_error, CAST(started_at AS CHAR), CAST(finished_at AS CHAR), last_sequence
		FROM runs WHERE id = ?`
	if lock {
		query += " FOR UPDATE"
	}
	var run recording.Run
	var config, output, runError, recordingError []byte
	var started string
	var finished sql.NullString
	err := tx.QueryRowContext(ctx, query, id).Scan(&run.ID, &run.AgentType, &run.AgentVersion, &run.Input, &config,
		&run.Status, &run.RecordingStatus, &output, &runError, &recordingError, &started, &finished, &run.LastSequence)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return run, fmt.Errorf("%w: %q", recording.ErrRunNotFound, id)
		}
		return run, fmt.Errorf("read run: %w", err)
	}
	run.Config = config
	for _, field := range []struct {
		data []byte
		dest any
	}{{output, &run.Output}, {runError, &run.Error}, {recordingError, &run.RecordingError}} {
		if len(field.data) != 0 {
			if err := json.Unmarshal(field.data, field.dest); err != nil {
				return run, fmt.Errorf("%w: decode stored run: %w", recording.ErrInvalidRecording, err)
			}
		}
	}
	run.StartedAt, err = time.Parse("2006-01-02 15:04:05", started)
	if err == nil && finished.Valid {
		var at time.Time
		at, err = time.Parse("2006-01-02 15:04:05", finished.String)
		run.FinishedAt = &at
	}
	if err != nil {
		return run, fmt.Errorf("%w: invalid run time", recording.ErrInvalidRecording)
	}
	return run, nil
}
