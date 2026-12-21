package mysql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/runtime/ports"
	api "github.com/resonaaaaa/AgentScope/runtime/transport/http"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeMySQL(t *testing.T) {
	dsn := os.Getenv("AGENTSCOPE_RUNTIME_TEST_DSN")
	if dsn == "" {
		t.Skip("dedicated runtime test database required")
	}
	ctx := t.Context()
	must(t, MigrateUp(ctx, dsn))
	must(t, MigrateUp(ctx, dsn))
	db, err := Open(ctx, dsn)
	must(t, err)
	defer db.Close()
	svc := application.New(db)
	owner := d.NewID()
	def := d.Definition{AgentType: "agent", AgentVersion: "1", Input: json.RawMessage(`{"n":1}`)}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		must(t, db.db.QueryRowContext(ctx, query, args...).Scan(&n))
		return n
	}
	checkRows := func(id string, n int) {
		if count("SELECT COUNT(*) FROM task_events WHERE task_id=?", id) != n || count("SELECT COUNT(*) FROM outbox_events o JOIN task_events e ON e.id=o.event_id WHERE e.task_id=?", id) != n {
			t.Fatal("non-atomic event writes")
		}
	}
	t.Run("E02 rollback", func(t *testing.T) {
		// Force a real outbox constraint error without modifying the schema.
		broken := application.New(failingStore{db})
		_, _, err := broken.Create(ctx, owner, "rollback", def)
		if !errors.Is(err, d.ErrStorageUnavailable) || count("SELECT COUNT(*) FROM tasks WHERE owner_id=?", owner) != 0 || count("SELECT COUNT(*) FROM task_idempotency WHERE owner_id=?", owner) != 0 {
			t.Fatal("create rollback", err)
		}
	})
	var id string
	t.Run("E01 E03 concurrent create", func(t *testing.T) {
		var created atomic.Int32
		var wg sync.WaitGroup
		ids := make(chan string, 100)
		start := make(chan struct{})
		for range 100 {
			wg.Go(func() {
				<-start
				v, newTask, err := svc.Create(ctx, owner, "key", def)
				if err != nil {
					t.Error(err)
					return
				}
				if newTask {
					created.Add(1)
				}
				ids <- v.ID
			})
		}
		close(start)
		wg.Wait()
		close(ids)
		for got := range ids {
			if id == "" {
				id = got
			}
			if id != got {
				t.Fatal("duplicate task")
			}
		}
		if created.Load() != 1 || count("SELECT COUNT(*) FROM tasks WHERE owner_id=?", owner) != 1 || count("SELECT COUNT(*) FROM task_idempotency WHERE owner_id=?", owner) != 1 {
			t.Fatal("invalid creation count", created.Load())
		}
		checkRows(id, 1)
		_, err := application.New(failingStore{db}).Cancel(ctx, owner, id)
		if !errors.Is(err, d.ErrStorageUnavailable) {
			t.Fatal(err)
		}
		v, err := svc.Get(ctx, owner, id)
		must(t, err)
		if v.Status != d.Pending || v.Version != 1 {
			t.Fatal("cancel rollback")
		}
		checkRows(id, 1)
	})
	t.Run("E05 E09 concurrent cancel", func(t *testing.T) {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for range 100 {
			wg.Go(func() {
				<-start
				v, err := svc.Cancel(ctx, owner, id)
				if err != nil || v.Status != d.Cancelled || v.Version != 2 || v.FinishedAt == nil {
					t.Error("cancel", err, v.Status)
				}
			})
		}
		close(start)
		wg.Wait()
		checkRows(id, 2)
		events, err := svc.Events(ctx, owner, id, 0, 10)
		must(t, err)
		if len(events) != 2 || events[0].Sequence != 1 || events[1].Sequence != 2 || events[1].Type != "TaskCancelled" {
			t.Fatal(events)
		}
	})
	t.Run("E06 completion race", func(t *testing.T) {
		v, _, err := svc.Create(ctx, owner, "race", def)
		must(t, err)
		advance := func(next d.TaskStatus, kind string) error {
			return db.WithinTx(ctx, func(tx ports.Tx) error {
				task, err := tx.Lock(ctx, owner, v.ID)
				if err != nil {
					return err
				}
				prev, ver := task.Status, task.Version
				if err = task.Transition(next, time.Now().UTC()); err != nil {
					return err
				}
				if err = tx.Update(ctx, task, prev, ver); err != nil {
					return err
				}
				e := d.TaskEvent{ID: d.NewID(), TaskID: v.ID, CreatedAt: task.UpdatedAt, Type: kind, Payload: []byte("{}")}
				if err = tx.Append(ctx, e); err != nil {
					return err
				}
				return tx.Enqueue(ctx, e)
			})
		}
		must(t, advance(d.Running, "AttemptStarted"))
		done := make(chan error, 1)
		go func() { done <- advance(d.Succeeded, "TaskSucceeded") }()
		_, err = svc.Cancel(ctx, owner, v.ID)
		must(t, err)
		must(t, <-done)
		got, err := svc.Cancel(ctx, owner, v.ID)
		must(t, err)
		if got.Status != d.Succeeded || got.Version < 3 || got.Version > 4 {
			t.Fatal(got.Status)
		}
		checkRows(v.ID, int(got.Version))
		stale := db.WithinTx(ctx, func(tx ports.Tx) error { return tx.Update(ctx, v, d.Pending, 1) })
		if !errors.Is(stale, d.ErrTaskStateConflict) {
			t.Fatal(stale)
		}
	})
	t.Run("expiry and payload", func(t *testing.T) {
		_, err := db.db.ExecContext(ctx, "UPDATE task_idempotency SET expires_at=created_at WHERE owner_id=? AND idempotency_key='key'", owner)
		must(t, err)
		req := def
		req.Input = []byte(`{"text":"` + strings.Repeat("a", 70000) + `"}`)
		task, created, err := svc.Create(ctx, owner, "key", req)
		must(t, err)
		if !created || task.ID == id || count("SELECT COUNT(*) FROM task_payloads WHERE task_id=?", task.ID) != 1 {
			t.Fatal("expected new large task")
		}
		got, err := svc.Get(ctx, owner, task.ID)
		must(t, err)
		if string(got.Input) != string(req.Input) {
			t.Fatal("payload changed")
		}
	})
	ownerA, ownerB := d.NewID(), d.NewID()
	h := api.New(svc, map[string]string{"a": ownerA, "b": ownerB})
	request := func(token, method, path, key, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/v1/tasks"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("X-Request-ID") == "" || strings.Contains(w.Body.String(), "sql:") {
			t.Fatalf("got %d want %d", w.Code, status)
		}
		return w.Body.Bytes()
	}
	body := `{"agent_type":"test","agent_version":"1","input":{"x":1,"y":2}}`
	raw := request("a", "POST", "", "same", body, 201)
	var task d.Task
	must(t, json.Unmarshal(raw, &task))
	request("a", "POST", "", "same", strings.Replace(body, `"x":1,"y":2`, `"y":2,"x":1`, 1), 200)
	request("a", "POST", "", "same", strings.Replace(body, "test", "other", 1), 409)
	request("b", "POST", "", "same", body, 201)
	request("a", "GET", "/"+task.ID, "", "", 200)
	request("a", "GET", "/"+task.ID+"/attempts", "", "", 200)
	request("a", "POST", "/"+task.ID+"/cancel", "", "", 200)
	if !strings.Contains(string(request("a", "GET", "/"+task.ID+"/events?after=1", "", "", 200)), "TaskCancelled") {
		t.Fatal("after")
	}
	for _, suffix := range []string{"", "/attempts", "/events"} {
		request("b", "GET", "/"+task.ID+suffix, "", "", 404)
	}
	request("b", "POST", "/"+task.ID+"/cancel", "", "", 404)
	request("bad", "GET", "", "", "", 401)
	request("a", "POST", "", "", strings.Replace(body, "{", `{"owner_id":"b",`, 1), 400)
	request("a", "GET", "?cursor=bad", "", "", 400)
	for i := range 51 {
		_, _, err = svc.Create(ctx, ownerA, fmt.Sprint(i), def)
		must(t, err)
	}
	_, err = db.db.ExecContext(ctx, "UPDATE tasks SET created_at='2026-01-01' WHERE owner_id=?", ownerA)
	must(t, err)
	seen := map[string]bool{}
	cursor := ""
	for {
		var page application.Page
		must(t, json.Unmarshal(request("a", "GET", "?status=pending&limit=7&cursor="+cursor, "", "", 200), &page))
		for _, row := range page.Tasks {
			if seen[row.ID] || row.Status != d.Pending || len(row.Input) > 0 {
				t.Fatal("invalid page")
			}
			seen[row.ID] = true
		}
		cursor = page.Next
		if cursor == "" {
			break
		}
	}
	if len(seen) != 51 {
		t.Fatal(len(seen))
	}
	t.Run("E10 connection lost before commit", func(t *testing.T) {
		key := "disconnect"
		err := db.WithinTx(ctx, func(repo ports.Tx) error {
			now := time.Now().UTC()
			_, err := repo.Reserve(ctx, d.IdempotencyRecord{
				OwnerID: owner, Key: key, TaskID: d.NewID(), RequestHash: "test",
				CreatedAt: now, ExpiresAt: now.Add(time.Hour),
			})
			if err != nil {
				return err
			}
			var conn uint64
			tr := repo.(tx)
			if err := tr.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&conn); err != nil {
				return err
			}
			// Only disconnect this test's own uncommitted transaction.
			if _, err := db.db.ExecContext(ctx, fmt.Sprintf("KILL CONNECTION %d", conn)); err != nil {
				return err
			}
			_, err = repo.Lock(ctx, owner, id)
			return err
		})
		if !errors.Is(err, d.ErrStorageUnavailable) || count("SELECT COUNT(*) FROM task_idempotency WHERE owner_id=? AND idempotency_key=?", owner, key) != 0 {
			t.Fatal("connection loss did not roll back", err)
		}
	})
	must(t, db.Close())
	request("a", "GET", "/"+task.ID, "", "", 503)
	request("a", "POST", "", "new", body, 503)
}

type failingStore struct{ *Store }

type failingTx struct{ ports.Tx }

func (s failingStore) WithinTx(ctx context.Context, fn func(ports.Tx) error) error {
	return s.Store.WithinTx(ctx, func(tx ports.Tx) error { return fn(failingTx{tx}) })
}

func (t failingTx) Enqueue(ctx context.Context, e d.TaskEvent) error {
	e.ID = "missing"
	return t.Tx.Enqueue(ctx, e)
}
