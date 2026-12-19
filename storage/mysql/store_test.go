package mysql_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/storage/mysql"
)

func TestInvalidPool(t *testing.T) {
	if _, err := mysql.New(nil); err == nil {
		t.Fatal("nil pool")
	}
	if _, err := mysql.Open(t.Context(), ""); err == nil {
		t.Fatal("empty DSN")
	}
}

func TestMySQLPublic(t *testing.T) {
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("dedicated database required")
	}
	ctx := t.Context()
	if err := mysql.MigrateUp(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	borrowed, err := mysql.New(pool)
	if err != nil {
		t.Fatal(err)
	}
	owned, err := mysql.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer owned.Close()
	id := "public-" + time.Now().UTC().Format("20060102150405.000000000")
	e := as.ExecutionEvent{RunID: id, EventID: id, Sequence: 1, At: time.Now().UTC(), Kind: as.EventRunStarted, Payload: []byte(`{"ReplaySourceRunID":"","Metadata":null}`)}
	if err := owned.Append(ctx, e); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := borrowed.Append(ctx, e); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := owned.Snapshot(canceled, id); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := borrowed.Close(); err != nil {
		t.Fatal(err)
	}
	if err := pool.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := borrowed.Append(ctx, e); !errors.Is(err, mysql.ErrClosed) {
		t.Fatal(err)
	}
	got, err := owned.Snapshot(ctx, id)
	if err != nil || len(got) != 1 {
		t.Fatal(err)
	}
	for range 2 {
		if err := owned.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := owned.Snapshot(ctx, id); !errors.Is(err, mysql.ErrClosed) {
		t.Fatal(err)
	}
}
