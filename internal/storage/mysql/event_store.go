package mysql

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

var (
	ErrEventConflict    = errors.New("event ID already exists with different content")
	ErrSequenceConflict = errors.New("event sequence is occupied by another event")
	ErrUnconfirmed      = errors.New("event write could not be confirmed")
)

type eventPayload struct {
	ModelInput  *agentscope.ModelRequest  `json:"model_input,omitempty"`
	ModelOutput *agentscope.ModelResponse `json:"model_output,omitempty"`
	ToolName    string                    `json:"tool_name,omitempty"`
	ToolInput   json.RawMessage           `json:"tool_input,omitempty"`
	ToolOutput  json.RawMessage           `json:"tool_output,omitempty"`
	Output      *agentscope.Message       `json:"output,omitempty"`
	Error       *recording.RecordedError  `json:"error,omitempty"`
}

type storedEvent struct {
	id       [16]byte
	runID    string
	sequence uint64
	kind     recording.EventKind
	callID   sql.NullString
	at       string
	payload  string
}

func packEvent(event recording.ExecutionEvent) (*storedEvent, error) {
	if err := event.Validate(); err != nil {
		return nil, err
	}
	if len(event.CallID) > 255 {
		return nil, errors.New("call ID exceeds 255 bytes")
	}
	data, err := json.Marshal(eventPayload{
		ModelInput: event.ModelInput, ModelOutput: event.ModelOutput,
		ToolName: event.ToolName, ToolInput: event.ToolInput, ToolOutput: event.ToolOutput,
		Output: event.Output, Error: event.Error,
	})
	if err != nil {
		return nil, fmt.Errorf("encode event payload: %w", err)
	}
	result := &storedEvent{
		runID: event.RunID, sequence: event.Sequence, kind: event.Kind,
		callID: sql.NullString{String: event.CallID, Valid: event.CallID != ""},
		at:     storageTime(event.At).Format(timestampLayout), payload: string(data),
	}
	if _, err := rand.Read(result.id[:]); err != nil {
		return nil, fmt.Errorf("generate event ID: %w", err)
	}
	return result, nil
}

func (e *storedEvent) insert(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO execution_events (event_id, run_id, `sequence`, kind, call_id, at, payload, payload_bytes) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		e.id[:], e.runID, e.sequence, e.kind, e.callID, e.at, e.payload, []byte(e.payload))
	return err
}

// Append writes one event and confirms ambiguous writes within this call.
func (r *Recorder) Append(ctx context.Context, event recording.ExecutionEvent) error {
	if ctx == nil {
		return errors.New("event context is nil")
	}
	var fixed *storedEvent
	failure := r.writeConfirmed(ctx, func() (*storedEvent, error) {
		err := r.appendOnce(ctx, event, &fixed)
		return fixed, err
	})
	if failure == nil {
		return nil
	}
	// A canceled caller or broken connection can outlive the write attempt.
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := r.markFailed(markCtx, event.RunID, failure); err != nil {
		failure = errors.Join(failure, err)
	}
	return failure
}

// writeConfirmed retries transient network failures and verifies ambiguous commits using a fixed storedEvent.
func (r *Recorder) writeConfirmed(ctx context.Context, attempt func() (*storedEvent, error)) error {
	const attempts = 3
	var failure error
	var unconfirmed error
	for i := 0; i < attempts; i++ {
		fixed, err := attempt()
		if err == nil {
			return nil
		}
		failure = err
		retry := isNetworkError(err)
		if fixed != nil && (retry || duplicateKey(err) || errors.Is(err, ErrSequenceConflict)) {
			found, verifyErr := r.verifyEvent(ctx, fixed)
			if found && verifyErr == nil {
				return nil
			}
			if errors.Is(verifyErr, ErrEventConflict) || errors.Is(verifyErr, ErrSequenceConflict) {
				failure = verifyErr
				break
			}
			unconfirmed = errors.Join(ErrUnconfirmed, err, verifyErr)
			failure = unconfirmed
			retry = retry || isNetworkError(verifyErr)
		}
		if !retry || ctx.Err() != nil {
			break
		}
	}
	if unconfirmed != nil && !errors.Is(failure, ErrUnconfirmed) && !errors.Is(failure, ErrEventConflict) && !errors.Is(failure, ErrSequenceConflict) {
		failure = errors.Join(unconfirmed, failure)
	}
	return failure
}

// appendOnce writes one event to the database and returns an error if the write could not be confirmed. It does not retry on network errors or duplicate keys.
func (r *Recorder) appendOnce(ctx context.Context, event recording.ExecutionEvent, fixed **storedEvent) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin event write: %w", err)
	}
	defer tx.Rollback()
	var status recording.RecordingStatus
	var lastSequence uint64
	if err := tx.QueryRowContext(ctx, `SELECT recording_status, last_sequence FROM runs WHERE id = ? FOR UPDATE`, event.RunID).Scan(&status, &lastSequence); err != nil {
		return fmt.Errorf("lock run: %w", err)
	}
	if *fixed != nil && (*fixed).sequence != lastSequence+1 {
		return ErrSequenceConflict
	}
	if status != recording.RecordingPending {
		return errors.New("run recording is no longer pending")
	}
	if *fixed == nil {
		event.Sequence = lastSequence + 1
		if event.At.IsZero() {
			event.At = time.Now()
		}
		packed, err := packEvent(event)
		if err != nil {
			return err
		}
		if err := validateCall(ctx, tx, event); err != nil {
			return err
		}
		*fixed = packed
	}
	if err := (*fixed).insert(ctx, tx); err != nil {
		return fmt.Errorf("insert event: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE runs SET last_sequence = ? WHERE id = ?`, (*fixed).sequence, event.RunID); err != nil {
		return fmt.Errorf("update event sequence: %w", err)
	}
	return tx.Commit()
}

// validateCall checks that the event is a call event and that it has a matching start event if it is a finished call. It returns an error if the event is not valid for appending.
func validateCall(ctx context.Context, tx *sql.Tx, event recording.ExecutionEvent) error {
	if !isCallStart(event.Kind) && event.Kind != recording.EventModelCallFinished && event.Kind != recording.EventToolCallFinished {
		return errors.New("append requires a call event")
	}
	var previous recording.EventKind
	var toolName sql.NullString
	err := tx.QueryRowContext(ctx, "SELECT kind, JSON_UNQUOTE(JSON_EXTRACT(payload, '$.tool_name')) FROM execution_events WHERE run_id = ? AND call_id = ? ORDER BY `sequence` DESC LIMIT 1", event.RunID, event.CallID).Scan(&previous, &toolName)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read previous call event: %w", err)
	}
	if isCallStart(event.Kind) {
		if err == nil {
			return errors.New("call ID already used")
		}
		return nil
	}
	if !matchesStart(previous, toolName.String, event) {
		return errors.New("finished call has no matching start")
	}
	return nil
}

func isCallStart(kind recording.EventKind) bool {
	return kind == recording.EventModelCallStarted || kind == recording.EventToolCallStarted
}

func matchesStart(kind recording.EventKind, toolName string, finished recording.ExecutionEvent) bool {
	return (kind == recording.EventModelCallStarted && finished.Kind == recording.EventModelCallFinished) ||
		(kind == recording.EventToolCallStarted && finished.Kind == recording.EventToolCallFinished && toolName == finished.ToolName)
}

// verifyEvent checks that the event was written correctly and returns true if it was. It returns ErrEventConflict if the event ID already exists with different content, ErrSequenceConflict if the event sequence is occupied by another event, and ErrUnconfirmed if the write could not be confirmed.
func (r *Recorder) verifyEvent(ctx context.Context, event *storedEvent) (bool, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT event_id = ?, (run_id = ? AND `sequence` = ? AND kind = ? AND (call_id <=> ?) AND at = ? AND payload = CAST(? AS JSON) AND payload_bytes = ?) FROM execution_events WHERE event_id = ? OR (run_id = ? AND `sequence` = ?)",
		event.id[:], event.runID, event.sequence, event.kind, event.callID, event.at, event.payload, []byte(event.payload), event.id[:], event.runID, event.sequence)
	if err != nil {
		return false, fmt.Errorf("verify event write: %w", err)
	}
	defer rows.Close()
	var matched bool
	for rows.Next() {
		var sameID, sameContent bool
		if err := rows.Scan(&sameID, &sameContent); err != nil {
			return false, err
		}
		if !sameID {
			return false, ErrSequenceConflict
		}
		if !sameContent {
			return false, ErrEventConflict
		}
		matched = true
	}
	return matched, rows.Err()
}

// markFailed sets the recording status to failed and records the error that caused the failure. It does not return an error if the run is already finished or if the recording status is no longer pending.
func (r *Recorder) markFailed(ctx context.Context, runID string, cause error) error {
	diagnostic, err := json.Marshal(recording.RecordError(&recording.WriteError{Stage: "append", Cause: cause}))
	if err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE runs SET recording_status = 'failed', recording_error = COALESCE(recording_error, ?)
		WHERE id = ? AND recording_status = 'pending' AND finished_at IS NULL`, string(diagnostic), runID); err != nil {
		return fmt.Errorf("mark recording failed: %w", err)
	}
	return nil
}

func isNetworkError(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, driver.ErrBadConn) || errors.Is(err, mysqldriver.ErrInvalidConn) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func duplicateKey(err error) bool {
	var mysqlErr *mysqldriver.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1062
}
