// Test coverage:
// - MySQL migration, ordered snapshots, and reads from a fresh connection pool.
// - Lost commit confirmation, event conflicts, and transactional finalization.
package mysql

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/trace"
)

func TestMySQLRecorder(t *testing.T) {
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("set AGENTSCOPE_MYSQL_TEST_DSN to an empty test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil || config.DBName == "" {
		t.Fatal("invalid test database configuration")
	}
	connector, err := mysqldriver.NewConnector(config)
	if err != nil {
		t.Fatal(err)
	}
	fault := &lostCommitConnector{Connector: connector}
	db := sql.OpenDB(fault)
	t.Cleanup(func() {
		_ = db.Close()
	})
	var tables int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE()`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("test database must be empty: tables=%d, err=%v", tables, err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := MigrateDown(cleanCtx, dsn, 0); err != nil {
			t.Errorf("rollback test migrations: %v", err)
		}
		if _, err := db.ExecContext(cleanCtx, `DROP TABLE IF EXISTS schema_migrations`); err != nil {
			t.Errorf("cleanup schema_migrations table: %v", err)
		}
	})
	if err := MigrateUp(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	if err := MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("idempotent MigrateUp failed: %v", err)
	}
	// Roll back the SDK tables and the run-query indexes.
	if err := MigrateDown(ctx, dsn, 2); err != nil {
		t.Fatalf("MigrateDown failed: %v", err)
	}
	var indexes int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.statistics
		WHERE table_schema=DATABASE() AND table_name='runs' AND index_name='idx_runs_started_at_id'`).Scan(&indexes); err != nil || indexes != 0 {
		t.Fatalf("query index still exists after down migration: %d, %v", indexes, err)
	}
	r, err := NewRecorder(db)
	if err != nil {
		t.Fatal(err)
	}
	// Seed the original schema before adding query indexes or SDK tables.
	const legacyID = "before-sdk"
	if err := r.StartRun(ctx, recording.Run{ID: legacyID, AgentType: "demo", AgentVersion: "v1", Input: "查询", Config: json.RawMessage(`{"model":"stub"}`)}); err != nil {
		t.Fatal(err)
	}
	if err := r.FinishRun(ctx, legacyID, &agentscope.Message{Role: agentscope.RoleAssistant, Content: "完成"}, nil); err != nil {
		t.Fatal(err)
	}
	before, err := r.Snapshot(ctx, legacyID)
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{1, 2} {
		if version == 2 {
			if err := MigrateDown(ctx, dsn, 1); err != nil {
				t.Fatal(err)
			}
		}
		if err := MigrateUp(ctx, dsn); err != nil {
			t.Fatalf("upgrade from %03d: %v", version, err)
		}
		after, err := r.Snapshot(ctx, legacyID)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("legacy snapshot changed after upgrade from %03d: %v, got %+v, want %+v", version, err, after, before)
		}
	}
	t.Run("frozen SDK history", func(t *testing.T) {
		data, err := os.ReadFile("../../../testdata/snapshots/v2-sync.json")
		if err != nil {
			t.Fatal(err)
		}
		var file struct{ Payload []agentscope.ExecutionEvent }
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(err)
		}
		store := r.SDK()
		for _, e := range file.Payload {
			if err := store.Append(ctx, e); err != nil {
				t.Fatal(err)
			}
		}
		id := file.Payload[0].RunID
		got, err := store.Snapshot(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		want, err := trace.FromEvents(id, file.Payload)
		if err != nil {
			t.Fatal(err)
		}
		projected, err := trace.FromEvents(id, got)
		if err != nil || !reflect.DeepEqual(want, projected) {
			t.Fatal("projection changed in storage", err)
		}
		var buf bytes.Buffer
		if err := snapshotfile.WriteSDKSnapshot(&buf, got); err != nil || !bytes.Equal(buf.Bytes(), data) {
			t.Fatalf("MySQL changed historical evidence: %v", err)
		}
	})
	t.Run("SDK event and outcome", func(t *testing.T) {
		store := r.SDK()
		scope, err := agentscope.NewScope(agentscope.ScopeConfig{Mode: agentscope.ModeRecord, Recorder: store})
		if err != nil {
			t.Fatal(err)
		}
		run, err := scope.StartRun(ctx, agentscope.RunOptions{Metadata: map[string]json.RawMessage{"sample": []byte("42")}})
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = run.ModelCall(ctx, agentscope.ModelRequest{}, agentscope.ModelExecutorFunc(func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error) {
			return agentscope.ModelResponse{}, nil
		}), agentscope.ModelCallOptions{InvocationKey: "a"})
		if err != nil {
			t.Fatal(err)
		}
		if err = run.Finish(ctx, agentscope.RunOutcome{Status: agentscope.RunStatusSucceeded}); err != nil {
			t.Fatal(err)
		}
		events, err := store.Snapshot(ctx, run.ID())
		if err != nil || len(events) != 4 || !strings.Contains(string(events[0].Payload), "sample") {
			t.Fatal(events, err)
		}
		if err = store.Append(ctx, events[3]); err != nil {
			t.Fatal(err)
		}
		if err = scope.Close(); err != nil {
			t.Fatal(err)
		}
	})
	appendEvent := func(t *testing.T, event recording.ExecutionEvent) {
		t.Helper()
		if err := r.Append(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	startRun := func(t *testing.T, id string) {
		t.Helper()
		if err := r.StartRun(ctx, recording.Run{ID: id, AgentType: "demo", AgentVersion: "v1", Input: "查询", Config: json.RawMessage(`{"model":"stub"}`)}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("durable ordered events with lost commit confirmation", func(t *testing.T) {
		fault.loseNext.Store(true)
		startRun(t, "persisted")
		fault.loseNext.Store(true)
		appendEvent(t, recording.ExecutionEvent{RunID: "persisted", Kind: recording.EventModelCallStarted, CallID: "model", ModelInput: &agentscope.ModelRequest{Model: "stub"}})
		appendEvent(t, recording.ExecutionEvent{RunID: "persisted", Kind: recording.EventModelCallFinished, CallID: "model", Error: recording.RecordError(context.Canceled)})
		const preciseInput = `{"id":9007199254740993.0}`
		appendEvent(t, recording.ExecutionEvent{RunID: "persisted", Kind: recording.EventToolCallStarted, CallID: "lookup", ToolName: "lookup", ToolInput: json.RawMessage(preciseInput)})
		appendEvent(t, recording.ExecutionEvent{RunID: "persisted", Kind: recording.EventToolCallFinished, CallID: "lookup", ToolName: "lookup", ToolOutput: json.RawMessage(`{"ok":true}`)})
		answer := &agentscope.Message{Role: agentscope.RoleAssistant, Content: "完成"}
		fault.loseNext.Store(true)
		if err := r.FinishRun(ctx, "persisted", answer, nil); err != nil {
			t.Fatal(err)
		}
		fresh := sql.OpenDB(connector)
		defer fresh.Close()
		reader, _ := NewRecorder(fresh)
		runSnapshot, err := reader.Snapshot(ctx, "persisted")
		run := runSnapshot.Run
		events := runSnapshot.Events
		if err != nil {
			t.Fatal(err)
		}
		if run.RecordingStatus != recording.RecordingComplete || run.Status != recording.RunSucceeded || run.Output == nil || run.Output.Content != answer.Content || run.LastSequence != 6 || len(events) != 6 {
			t.Fatalf("unexpected run or event count: %+v, %d events", run, len(events))
		}
		if events[1].ModelInput.Model != "stub" || events[2].Error.Code != "context.canceled" || string(events[3].ToolInput) != preciseInput || events[4].ToolName != "lookup" || events[5].Kind != recording.EventRunFinished {
			t.Fatalf("unexpected event payloads: %+v", events)
		}
	})

	t.Run("incomplete finish with lost commit confirmation still reports incomplete", func(t *testing.T) {
		startRun(t, "persisted-incomplete")
		appendEvent(t, recording.ExecutionEvent{RunID: "persisted-incomplete", Kind: recording.EventToolCallStarted, CallID: "lookup", ToolName: "lookup", ToolInput: json.RawMessage(`{"id":1}`)})
		fault.loseNext.Store(true)
		err := r.FinishRun(ctx, "persisted-incomplete", &agentscope.Message{Role: agentscope.RoleAssistant, Content: "完成"}, nil)
		var writeErr *recording.WriteError
		if !errors.As(err, &writeErr) || writeErr.Stage != "incomplete" {
			t.Fatalf("expected incomplete write error, got %v", err)
		}
		runSnapshot, snapErr := r.Snapshot(ctx, "persisted-incomplete")
		run := runSnapshot.Run
		events := runSnapshot.Events
		if snapErr != nil || run.RecordingStatus != recording.RecordingFailed || run.Status != recording.RunSucceeded || len(events) != 3 {
			t.Fatalf("unexpected incomplete snapshot: %+v, %d events, %v", run, len(events), snapErr)
		}
	})

	t.Run("conflicting events", func(t *testing.T) {
		startRun(t, "conflict")
		event := recording.ExecutionEvent{RunID: "conflict", Kind: recording.EventToolCallStarted, CallID: "lookup", ToolName: "lookup", ToolInput: json.RawMessage(`{"id":1}`)}
		var fixed *storedEvent
		if err := r.appendOnce(ctx, event, &fixed); err != nil {
			t.Fatal(err)
		}
		differentID := *fixed
		differentID.id[0] ^= 1
		if _, err := r.verifyEvent(ctx, &differentID); !errors.Is(err, ErrSequenceConflict) {
			t.Fatalf("sequence conflict: %v", err)
		}
		differentPayload := *fixed
		differentPayload.payload = `{"tool_name":"lookup","tool_input":{"id":2}}`
		if _, err := r.verifyEvent(ctx, &differentPayload); !errors.Is(err, ErrEventConflict) {
			t.Fatalf("payload conflict: %v", err)
		}
		if err := r.Append(ctx, recording.ExecutionEvent{RunID: "conflict", Kind: recording.EventToolCallFinished, CallID: "lookup", ToolName: "other", ToolOutput: json.RawMessage(`true`)}); err == nil {
			t.Fatal("accepted a different tool name")
		}
		if err := r.FinishRun(ctx, "conflict", nil, &recording.WriteError{Stage: "tool_call_finished"}); err == nil {
			t.Fatal("finalized an incomplete recording without an error")
		}
		runSnapshot, err := r.Snapshot(ctx, "conflict")
		run := runSnapshot.Run
		events := runSnapshot.Events
		if err != nil || run.RecordingStatus != recording.RecordingFailed || run.Status != recording.RunFailed || len(events) != 3 {
			t.Fatalf("unexpected incomplete recording: %+v, %d events, %v", run, len(events), err)
		}
	})

	t.Run("finish rolls back when event insert fails", func(t *testing.T) {
		startRun(t, "rollback")
		fault.failEventInsert.Store(true)
		if err := r.FinishRun(ctx, "rollback", &agentscope.Message{Role: agentscope.RoleAssistant, Content: "done"}, nil); err == nil {
			t.Fatal("failed insert returned success")
		}
		runSnapshot, err := r.Snapshot(ctx, "rollback")
		run := runSnapshot.Run
		events := runSnapshot.Events
		if err != nil || run.Status != recording.RunRunning || run.RecordingStatus != recording.RecordingPending || run.FinishedAt != nil || len(events) != 1 {
			t.Fatalf("finish did not roll back: %+v, %d events, %v", run, len(events), err)
		}
	})
}

// lostCommitConnector wraps a MySQL connector and simulates a lost commit by returning an EOF error on the next Commit call after the first successful commit.
type lostCommitConnector struct {
	driver.Connector
	loseNext        atomic.Bool
	failEventInsert atomic.Bool
}

func (c *lostCommitConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &lostCommitConn{Conn: conn, loseNext: &c.loseNext, failEventInsert: &c.failEventInsert}, nil
}

// lostCommitConn wraps a connection and simulates a lost commit by returning an EOF error on the next Commit call after the first successful commit.
type lostCommitConn struct {
	driver.Conn
	loseNext        *atomic.Bool
	failEventInsert *atomic.Bool
}

func (c *lostCommitConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if strings.HasPrefix(query, "INSERT INTO execution_events") && c.failEventInsert.Swap(false) {
		return nil, errors.New("injected event insert failure")
	}
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
}

func (c *lostCommitConn) BeginTx(ctx context.Context, options driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}
	return &lostCommitTx{Tx: tx, loseNext: c.loseNext}, nil
}

// lostCommitTx wraps a transaction and simulates a lost commit by returning an EOF error on the next Commit call after the first successful commit.
type lostCommitTx struct {
	driver.Tx
	loseNext *atomic.Bool
}

func (tx *lostCommitTx) Commit() error {
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	if tx.loseNext.Swap(false) {
		return io.EOF
	}
	return nil
}
