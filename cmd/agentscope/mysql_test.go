package main

import (
	"bytes"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/storage/mysql"
	"os"
	"path/filepath"
	"testing"
)

func TestMySQLCLI(t *testing.T) {
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated MySQL")
	}
	ctx := t.Context()
	t.Setenv(dsnKey, dsn)
	if err := mysql.MigrateUp(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	db, err := mysql.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	scope, _ := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: db})
	r, err := scope.StartRun(ctx, as.RunOptions{AgentType: "cli", AgentVersion: "1", Input: as.TextEvidence("private payload")})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.TextEvidence("private output")}); err != nil {
		t.Fatal(err)
	}
	scope.Close()
	dest := filepath.Join(t.TempDir(), "run.json")
	for _, args := range [][]string{{"runs", "--agent-type", "cli", "--status", "succeeded", "--json"}, {"inspect", "run", r.ID()}, {"export", "run", r.ID(), "--format", "replay", "--out", dest}, {"diff", "run", r.ID(), "snapshot", dest}, {"export", "run", r.ID(), "--format", "diagnostic", "--out", dest}, {"inspect", "snapshot", dest}} {
		var buf bytes.Buffer
		if code := run(ctx, args, &buf, &buf); code != 0 || bytes.Contains(buf.Bytes(), []byte("private")) {
			t.Fatal(args, code, buf.String())
		}
	}
}
