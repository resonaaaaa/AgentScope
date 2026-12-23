package mysql

import (
	"errors"
	"sync"
	"testing"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestExecutionMySQL(t *testing.T) {
	ctx := t.Context()
	db := schedulerDB(t)
	svc := application.New(db)
	s := application.NewScheduler(db)
	owner, worker := d.NewID(), d.NewID()
	_, err := s.Register(ctx, worker, d.Registration{MaxConcurrency: 1, Capabilities: []d.WorkerCapability{{AgentType: owner, AgentVersion: "1", SchemaVersion: "1"}}})
	must(t, err)
	create := func() string {
		t.Helper()
		task, _, err := svc.Create(ctx, owner, "", d.Definition{AgentType: owner, AgentVersion: "1", Input: []byte("{}"), Policy: d.ExecutionPolicy{MaxAttempts: 2}})
		must(t, err)
		return task.ID
	}
	check := func(id string, status d.TaskStatus, code string) {
		t.Helper()
		task, err := svc.Get(ctx, owner, id)
		must(t, err)
		if task.Status != status || task.ErrorCode != code {
			t.Fatal(task)
		}
		if status != d.Succeeded {
			if _, err = svc.Result(ctx, owner, id); !errors.Is(err, d.ErrTaskNotFound) {
				t.Fatal("unexpected result", err)
			}
		}
	}
	start := func(id string) (string, d.Submission) {
		t.Helper()
		a, err := s.Claim(ctx, worker, d.NewID())
		must(t, err)
		if a == nil || a.Task.ID != id {
			t.Fatal(a)
		}
		v := d.Submission{RunID: d.NewID(), FencingToken: a.Lease.FencingToken}
		attempt := a.Attempt.ID
		_, err = s.Act(ctx, worker, attempt, v.FencingToken, d.Start)
		must(t, err)
		must(t, s.Submit(ctx, worker, attempt, d.BindRun, v))
		must(t, s.Submit(ctx, worker, attempt, d.BindRun, v))
		return attempt, v
	}
	id := create()
	attempt, v := start(id)
	v.Result = []byte(`{"x":2,"z":1}`)
	if err = s.Submit(ctx, "other", attempt, d.Complete, v); !errors.Is(err, d.ErrLeaseLost) {
		t.Fatal(err)
	}
	invalid := v
	invalid.Result = make([]byte, d.MaxResultBytes+1)
	if err = s.Submit(ctx, worker, attempt, d.Complete, invalid); !errors.Is(err, d.ErrInvalidTaskInput) {
		t.Fatal(err)
	}
	// Overflow the next event sequence after the result and attempt have been written.
	fake := d.NewID()
	_, err = db.db.ExecContext(ctx, "INSERT INTO task_events(id,task_id,sequence,event_type,payload,created_at) VALUES(?,?,18446744073709551615,'fault','{}',UTC_TIMESTAMP())", fake, id)
	must(t, err)
	if err = s.Submit(ctx, worker, attempt, d.Complete, v); !errors.Is(err, d.ErrStorageUnavailable) {
		t.Fatal("rollback", err)
	}
	check(id, d.Running, "")
	_, err = db.db.ExecContext(ctx, "DELETE FROM task_events WHERE id=?", fake)
	must(t, err)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if e := s.Submit(ctx, worker, attempt, d.Complete, v); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	check(id, d.Succeeded, "")
	v.Result = []byte(`{"z":1, "x":2}`)
	must(t, s.Submit(ctx, worker, attempt, d.Complete, v))
	v.Result = []byte("42")
	if err = s.Submit(ctx, worker, attempt, d.Complete, v); !errors.Is(err, d.ErrIdempotencyConflict) {
		t.Fatal("different result", err)
	}
	if _, err = svc.Result(ctx, "other", id); !errors.Is(err, d.ErrTaskNotFound) {
		t.Fatal("owner leak")
	}
	result, err := svc.Result(ctx, owner, id)
	must(t, err)
	if string(result.Result) != `{"x":2,"z":1}` {
		t.Fatal(result)
	}
	var n int
	must(t, db.db.QueryRow("SELECT COUNT(*) FROM task_events e JOIN outbox_events o ON o.event_id=e.id WHERE e.task_id=?", id).Scan(&n))
	if n != 5 {
		t.Fatal("duplicate events", n)
	}
	id = create()
	first, failed := start(id)
	failed.Failure = &d.Failure{Code: "rate_limited", Message: "later", Retryable: true}
	must(t, s.Submit(ctx, worker, first, d.Fail, failed))
	check(id, d.Pending, "")
	second, retry := start(id)
	must(t, s.Submit(ctx, worker, first, d.Fail, failed))
	stale := retry
	stale.FencingToken = failed.FencingToken
	stale.Result = []byte("1")
	if err = s.Submit(ctx, worker, second, d.Complete, stale); !errors.Is(err, d.ErrLeaseLost) {
		t.Fatal(err)
	}
	retry.Failure = failed.Failure
	must(t, s.Submit(ctx, worker, second, d.Fail, retry))
	check(id, d.Failed, "max_attempts_exceeded")
	attempts, err := svc.Attempts(ctx, owner, id)
	must(t, err)
	if len(attempts) != 2 || *attempts[0].RunID == *attempts[1].RunID || *attempts[0].ErrorMessage != "later" || *attempts[1].ErrorCode != "rate_limited" {
		t.Fatal(attempts)
	}
	id = create()
	attempt, v = start(id)
	v.Failure = &d.Failure{Code: "invalid_input", Message: "invalid"}
	must(t, s.Submit(ctx, worker, attempt, d.Fail, v))
	check(id, d.Failed, "invalid_input")
	id = create()
	attempt, v = start(id)
	_, err = svc.Cancel(ctx, owner, id)
	must(t, err)
	v.Result = []byte("1")
	must(t, s.Submit(ctx, worker, attempt, d.Complete, v))
	check(id, d.Cancelled, "")
	id = create()
	attempt, v = start(id)
	_, err = db.db.ExecContext(ctx, "UPDATE task_leases SET expires_at=UTC_TIMESTAMP()-INTERVAL 1 SECOND WHERE task_id=?", id)
	must(t, err)
	v.Result = []byte("1")
	if err = s.Submit(ctx, worker, attempt, d.Complete, v); !errors.Is(err, d.ErrLeaseLost) {
		t.Fatal("late success", err)
	}
	must(t, db.Reap(ctx))
	check(id, d.Pending, "")
	_, err = svc.Cancel(ctx, owner, id)
	must(t, err)
}
