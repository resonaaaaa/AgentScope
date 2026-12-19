// Tests query, inspect, export, Diff, evaluation and Suite parity against persisted MySQL fixtures.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/resonaaaaa/AgentScope/agentscope"
	mysqlstorage "github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/replay"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestMySQLCLI(t *testing.T) {
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("set AGENTSCOPE_MYSQL_TEST_DSN to a dedicated test schema")
	}
	t.Setenv(dsnKey, dsn)
	ctx := t.Context()
	if err := mysqlstorage.MigrateUp(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	id := "p1-cli-" + time.Now().UTC().Format("20060102-150405.000000000")
	candidate := id + "-candidate"
	store, closeDB, err := connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	connector, err := mysqldriver.NewConnector(config)
	if err != nil {
		t.Fatal(err)
	}
	cleanup := sql.OpenDB(connector)
	t.Cleanup(func() {
		defer cleanup.Close()
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, query := range []string{"DELETE FROM execution_events WHERE run_id IN (?, ?)", "DELETE FROM runs WHERE id IN (?, ?)"} {
			if _, err := cleanup.ExecContext(cleanCtx, query, id, candidate); err != nil {
				t.Error(err)
			}
		}
	})
	saveRun := func(runID, answer string) {
		t.Helper()
		if err := store.StartRun(ctx, recording.Run{ID: runID, AgentType: id, AgentVersion: "v1", Input: "fixture"}); err != nil {
			t.Fatal(err)
		}
		for _, event := range []recording.ExecutionEvent{
			{RunID: runID, Kind: recording.EventToolCallStarted, CallID: "eval-call", ToolName: "lookup", ToolInput: []byte(`{"id":1}`)},
			{RunID: runID, Kind: recording.EventToolCallFinished, CallID: "eval-call", ToolName: "lookup", ToolOutput: []byte("true")},
		} {
			if err := store.Append(ctx, event); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.FinishRun(ctx, runID, &agentscope.Message{Role: agentscope.RoleAssistant, Content: answer}, nil); err != nil {
			t.Fatal(err)
		}
	}
	saveRun(id, "saved answer")
	saveRun(candidate, "candidate answer")
	execute := func(args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := run(ctx, args, &out, &stderr); code != 0 {
			t.Fatalf("CLI returned %d: %s", code, stderr.String())
		}
		return out.String()
	}
	// The same ID in both tables must never trigger fallback to another protocol.
	sdk := store.SDK()
	t.Cleanup(func() {
		for _, q := range []string{"DELETE FROM sdk_events WHERE run_id=?", "DELETE FROM sdk_runs WHERE run_id=?"} {
			if _, err := cleanup.ExecContext(context.Background(), q, id); err != nil {
				t.Error(err)
			}
		}
	})
	for i, payload := range []string{`{"ReplaySourceRunID":"","Metadata":null}`, `{"Status":"succeeded","Error":null}`} {
		kind := agentscope.EventRunStarted
		if i == 1 {
			kind = agentscope.EventRunFinished
		}
		if err := sdk.Append(ctx, agentscope.ExecutionEvent{RunID: id, EventID: id + kind, Sequence: uint64(i + 1), At: time.Now().UTC(), Kind: kind, Payload: []byte(payload)}); err != nil {
			t.Fatal(err)
		}
	}
	if got := execute("inspect", "sdk-run", id, "--json"); !strings.Contains(got, `"Version":2`) || strings.Contains(got, "saved answer") {
		t.Fatal(got)
	}
	if got := execute("runs", "--agent-type", id, "--json"); !strings.Contains(got, id) {
		t.Fatal("saved run not listed")
	}
	if got := execute("inspect", "run", id, "--json"); !strings.Contains(got, "saved answer") {
		t.Fatal("inspect omitted the saved result")
	}
	dir := t.TempDir()
	replayPath, diagnosticPath := filepath.Join(dir, "replay.json"), filepath.Join(dir, "diagnostic.json")
	execute("export", "run", id, "--format", "replay", "--out", replayPath)
	execute("export", "run", id, "--format", "diagnostic", "--out", diagnosticPath)
	for _, args := range [][]string{
		{"diff", "run", id, "run", candidate, "--json"},
		{"diff", "snapshot", replayPath, "run", candidate, "--json"},
		{"diff", "run", candidate, "snapshot", replayPath, "--json"},
	} {
		got := execute(args...)
		if !strings.Contains(got, `"first_divergence":{"run_result":true}`) || !strings.Contains(got, "run.output.content") ||
			strings.Contains(got, "saved answer") || strings.Contains(got, "candidate answer") {
			t.Fatalf("unexpected diff: %s", got)
		}
	}
	rules := writeEvalFile(t, `{"schema_version":"1.0.0","rules":[{"id":"status","type":"run.status","expected":"succeeded"},{"id":"id","type":"tool.arguments","tool":"lookup","path":"/id","expected":2}]}`)
	evaluateSource := func(kind, value string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		code := run(ctx, []string{"eval", kind, value, "--rules", rules, "--json"}, &out, &stderr)
		if code != 1 || stderr.Len() != 0 || !strings.Contains(out.String(), `"step_index":0,"started_sequence":2,"call_id":"eval-call"`) || !strings.Contains(out.String(), `"passed_count":1`) {
			t.Fatalf("eval %s exit=%d, stderr=%s, report=%s", kind, code, stderr.String(), out.String())
		}
		return out.String()
	}
	dbReport := evaluateSource("run", id)
	ruleConfig, err := os.ReadFile(rules)
	if err != nil {
		t.Fatal(err)
	}
	file := snapshotSource(replayPath)
	suitePath := suiteWithCases(t, string(ruleConfig), strings.Join([]string{
		suiteCaseJSON("database-candidate", runSource(id), file),
		suiteCaseJSON("file-candidate", file, runSource(id)),
	}, ","))
	report := runSuiteReport(t, ctx, suitePath, 1)
	if report.Counts() != (regression.Counts{Total: 2, Failed: 2}) {
		t.Fatal("wrong Suite counts")
	}
	dbCase, fileCase := report.Cases[0], report.Cases[1]
	if dbCase.Diff == nil || fileCase.Diff == nil || dbCase.Diff.ChangeCount != 0 || fileCase.Diff.ChangeCount != 0 ||
		!reflect.DeepEqual(dbCase.Evaluation, fileCase.Evaluation) ||
		dbCase.Evaluation.Results[1].Issues[0].Location.StartedSequence != 2 {
		t.Fatal("mixed Suite sources did not preserve the result and call location")
	}
	t.Setenv(dsnKey, "")
	if got := evaluateSource("snapshot", replayPath); got != dbReport {
		t.Fatal("MySQL and exported snapshot reports differ")
	}
	if got := execute("inspect", "snapshot", replayPath); !strings.Contains(got, "saved answer") {
		t.Fatal("offline file inspect omitted the answer")
	}
	for _, path := range []string{replayPath, diagnosticPath} {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		session, err := replay.OpenFileSession(ctx, snapshotfile.Loader{}, f)
		_ = f.Close()
		if path == replayPath {
			if err != nil || session.Run().ID != id {
				t.Fatalf("replay file rejected: %v", err)
			}
		} else {
			var failure *replay.ReplayError
			if !errors.As(err, &failure) || failure.Kind != replay.ErrKindInvalidRecording {
				t.Fatalf("diagnostic file accepted by Replay: %v", err)
			}
		}
	}
}
