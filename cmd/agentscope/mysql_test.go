// Tests query, inspect, export, and Diff against persisted MySQL fixtures.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/resonaaaaa/AgentScope/agentscope"
	mysqlstorage "github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/recording"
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
	if err := store.StartRun(ctx, recording.Run{ID: id, AgentType: id, AgentVersion: "v1", Input: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(ctx, id, &agentscope.Message{Role: agentscope.RoleAssistant, Content: "saved answer"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := store.StartRun(ctx, recording.Run{ID: candidate, AgentType: id, AgentVersion: "v1", Input: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishRun(ctx, candidate, &agentscope.Message{Role: agentscope.RoleAssistant, Content: "candidate answer"}, nil); err != nil {
		t.Fatal(err)
	}
	execute := func(args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := run(ctx, args, &out, &stderr); code != 0 {
			t.Fatalf("CLI returned %d: %s", code, stderr.String())
		}
		return out.String()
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
	t.Setenv(dsnKey, "")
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
