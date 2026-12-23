package mysql

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/resonaaaaa/AgentScope/agentscope"
)

type SDKStore struct{ db *sql.DB }

func New(ctx context.Context, db *sql.DB) (*SDKStore, error) {
	if db == nil {
		return nil, agentscope.ErrInvalidConfig
	}
	if err := checkSchema(ctx, db, false); err != nil {
		return nil, err
	}
	return &SDKStore{db}, nil
}

// Serialize writers on the run row. An identical retry confirms an earlier
// commit even if the first connection lost the server's acknowledgement.
func (s *SDKStore) Append(ctx context.Context, e agentscope.ExecutionEvent) error {
	if err := agentscope.ValidateEvent(e); err != nil {
		return err
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return errors.Join(agentscope.ErrCommitUnknown, err)
	}
	defer tx.Rollback()
	if e.Kind == agentscope.EventRunStarted {
		var opts agentscope.RunOptions
		if err = json.Unmarshal(e.Payload, &opts); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO sdk_runs(run_id,options,last_sequence,agent_type,agent_version,started_ns) VALUES(?,?,0,?,?,?) ON DUPLICATE KEY UPDATE run_id=run_id", e.RunID, e.Payload, opts.AgentType, opts.AgentVersion, e.At.UnixNano()); err != nil {
			return errors.Join(agentscope.ErrCommitUnknown, err)
		}
	}
	var last uint64
	var finished bool
	if err = tx.QueryRowContext(ctx, "SELECT last_sequence,outcome IS NOT NULL FROM sdk_runs WHERE run_id=? FOR UPDATE", e.RunID).Scan(&last, &finished); err != nil {
		return errors.Join(agentscope.ErrCommitUnknown, err)
	}
	if e.Sequence <= last {
		var previous []byte
		if err = tx.QueryRowContext(ctx, "SELECT event_data FROM sdk_events WHERE run_id=? AND seq=?", e.RunID, e.Sequence).Scan(&previous); err != nil {
			return errors.Join(agentscope.ErrCommitUnknown, err)
		}
		var old agentscope.ExecutionEvent
		if json.Unmarshal(previous, &old) == nil && agentscope.SameEvent(old, e) {
			return nil
		}
		return agentscope.ErrRecordingIntegrity
	}
	if finished || e.Sequence != last+1 {
		return agentscope.ErrRecordingIntegrity
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO sdk_events(run_id,seq,event_id,event_data) VALUES(?,?,?,?)", e.RunID, e.Sequence, e.EventID, data); err != nil {
		return err
	}
	switch e.Kind {
	case agentscope.EventRunFinished:
		var o agentscope.RunOutcome
		if err = json.Unmarshal(e.Payload, &o); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE sdk_runs SET last_sequence=?,outcome=?,status=?,finished_ns=?,complete=(pending=0) WHERE run_id=?", e.Sequence, e.Payload, o.Status, e.At.UnixNano(), e.RunID)
	default:
		delta := 0
		switch e.Kind {
		case agentscope.EventModelCallStarted, agentscope.EventToolCallStarted:
			delta = 1
		case agentscope.EventModelCallFinished, agentscope.EventToolCallFinished:
			delta = -1
		}
		_, err = tx.ExecContext(ctx, "UPDATE sdk_runs SET last_sequence=?,pending=pending+? WHERE run_id=?", e.Sequence, delta, e.RunID)
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return errors.Join(agentscope.ErrCommitUnknown, err)
	}
	return nil
}

func (s *SDKStore) Snapshot(ctx context.Context, id string) ([]agentscope.ExecutionEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq,event_id,event_data,last_sequence,
        IF(seq=1,options,NULL), IF(seq=last_sequence,outcome,NULL)
        FROM sdk_events JOIN sdk_runs USING(run_id) WHERE run_id=? ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []agentscope.ExecutionEvent
	var last uint64
	for rows.Next() {
		var data, options, outcome []byte
		var seq uint64
		var eid string
		if err = rows.Scan(&seq, &eid, &data, &last, &options, &outcome); err != nil {
			return nil, err
		}
		var e agentscope.ExecutionEvent
		if json.Unmarshal(data, &e) != nil || e.Sequence != seq || e.EventID != eid {
			return nil, agentscope.ErrReplayIntegrity
		}
		if seq == 1 && !bytes.Equal(options, e.Payload) || (outcome != nil) != (e.Kind == agentscope.EventRunFinished) || outcome != nil && !bytes.Equal(outcome, e.Payload) {
			return nil, agentscope.ErrReplayIntegrity
		}
		events = append(events, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(events) == 0 {
		return nil, agentscope.ErrRunNotFound
	}
	if last != uint64(len(events)) {
		return nil, agentscope.ErrReplayIntegrity
	}
	if err = agentscope.ValidateEvents(id, events); err != nil {
		return nil, err
	}
	return events, nil
}
