package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/integrations/eino/examples/research"
	"github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

func TestMySQLDemo(t *testing.T) {
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a dedicated test database")
	}
	if err := mysql.MigrateUp(t.Context(), dsn); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTSCOPE_MYSQL_DSN", dsn)
	verifyRecord(t, "mysql")
}
func TestDemo(t *testing.T) { verifyRecord(t, "memory") }
func verifyRecord(t *testing.T, store string) {
	file := filepath.Join(t.TempDir(), "snapshot.json")
	if err := run(t.Context(), as.ModeRecord, "mock", file, "", store, research.Question); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := snapshotfile.LoadSDKSnapshot(context.Background(), f); err != nil {
		t.Fatal(err)
	}
}
