package mysql

import (
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func schedulerDB(t *testing.T) *Store {
	dsn := os.Getenv("AGENTSCOPE_RUNTIME_TEST_DSN")
	if dsn == "" {
		t.Skip("dedicated runtime test database required")
	}
	must(t, MigrateUp(t.Context(), dsn))
	db, err := Open(t.Context(), dsn)
	must(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSchedulerMySQL(t *testing.T) {
	ctx := t.Context()
	db := schedulerDB(t)
	svc := application.New(db)
	s := application.NewScheduler(db)
	owner, worker, other := d.NewID(), d.NewID(), d.NewID()
	def := d.Definition{Input: []byte("{}"), AgentType: owner, AgentVersion: "1", SchemaVersion: "1", Policy: d.ExecutionPolicy{MaxAttempts: 2}}
	reg := d.Registration{MaxConcurrency: 1, Capabilities: []d.WorkerCapability{{AgentType: owner, AgentVersion: "1", SchemaVersion: "1"}}}
	create := func() d.Task {
		t.Helper()
		v, _, e := svc.Create(ctx, owner, "", def)
		must(t, e)
		return v
	}
	get := func(id string) d.Task { t.Helper(); v, e := svc.Get(ctx, owner, id); must(t, e); return v }
	exec := func(q string, args ...any) { t.Helper(); _, e := db.db.ExecContext(ctx, q, args...); must(t, e) }
	claim := func(id, key string) *d.Assignment { t.Helper(); a, e := s.Claim(ctx, id, key); must(t, e); return a }
	first := create()
	// E01-E04: registration replaces capability sets, heartbeat preserves drain.
	for _, c := range []d.WorkerCapability{{AgentType: owner, AgentVersion: "2", SchemaVersion: "1"}, {AgentType: owner, AgentVersion: "1", SchemaVersion: "2"}} {
		_, e := s.Register(ctx, worker, d.Registration{MaxConcurrency: 1, Capabilities: []d.WorkerCapability{c}})
		must(t, e)
		if claim(worker, d.NewID()) != nil {
			t.Fatal("capability mismatch")
		}
	}
	w, e := s.Register(ctx, worker, reg)
	must(t, e)
	snapshot, e := s.Worker(ctx, worker)
	must(t, e)
	if !snapshot.LastHeartbeatAt.Equal(w.LastHeartbeatAt) || snapshot.Status != d.Active {
		t.Fatal(snapshot)
	}
	_, e = s.Touch(ctx, worker, true)
	must(t, e)
	h, e := s.Touch(ctx, worker, false)
	must(t, e)
	if h.ID != worker || h.Status != d.Draining || !h.LastHeartbeatAt.After(w.LastHeartbeatAt) || len(h.Capabilities) != 1 || h.Capabilities[0] != reg.Capabilities[0] {
		t.Fatal(h)
	}
	if _, e = s.Claim(ctx, worker, d.NewID()); !errors.Is(e, d.ErrWorkerUnavailable) {
		t.Fatal(e)
	}
	exec("UPDATE workers SET last_heartbeat_at=UTC_TIMESTAMP()-INTERVAL 1 MINUTE WHERE id=?", worker)
	must(t, db.MarkOffline(ctx))
	if _, e = s.Touch(ctx, worker, false); !errors.Is(e, d.ErrWorkerUnavailable) {
		t.Fatal(e)
	}
	// E05-E08: simultaneous claims for one task.
	var wg sync.WaitGroup
	wins := make(chan *d.Assignment, 16)
	key := d.NewID()
	start := make(chan struct{})
	for i := range 16 {
		id := d.NewID()
		_, e = s.Register(ctx, id, reg)
		must(t, e)
		wg.Go(func() {
			<-start
			a, err := s.Claim(ctx, id, key)
			if err != nil {
				t.Error(i, err)
			} else if a != nil {
				wins <- a
			}
		})
	}
	close(start)
	wg.Wait()
	if len(wins) != 1 {
		t.Fatalf("claims: %d", len(wins))
	}
	a := <-wins
	l := a.Lease
	worker = l.WorkerID
	if l.TaskID != first.ID || a.Attempt.Status != "leased" || l.AttemptID != a.Attempt.ID || a.Task.Status != d.Running || *a.Task.CurrentAttemptID != l.AttemptID || l.FencingToken != 1 {
		t.Fatal(a)
	}
	second := create()
	for range 12 {
		wg.Go(func() {
			x, err := s.Claim(ctx, worker, d.NewID())
			if err != nil || x != nil {
				t.Errorf("capacity: %v %v", x, err)
			}
		})
	}
	wg.Wait()
	replay := claim(worker, key)
	if replay == nil || replay.Lease != l || claim(worker, d.NewID()) != nil {
		t.Fatal("claim replay or capacity")
	}
	_, e = svc.Cancel(ctx, owner, second.ID)
	must(t, e)
	act := func(id string, l d.Lease, op d.Action) error {
		_, err := s.Act(ctx, id, l.AttemptID, l.FencingToken, op)
		return err
	}
	if !errors.Is(act(other, l, d.Start), d.ErrLeaseLost) {
		t.Fatal("foreign start")
	}
	must(t, act(worker, l, d.Start))
	must(t, act(worker, l, d.Start))
	_, e = s.Touch(ctx, worker, true)
	must(t, e)
	if replay := claim(worker, key); replay == nil || replay.Lease != l {
		t.Fatal("heartbeat renewed lease")
	}
	renewed, e := s.Act(ctx, worker, l.AttemptID, l.FencingToken, d.Renew)
	must(t, e)
	if !renewed.ExpiresAt.After(l.ExpiresAt) {
		t.Fatal("E09 renewal")
	}
	// E10-E18: restart the store and race expired renewals against multiple reapers.
	exec("UPDATE task_leases SET expires_at=UTC_TIMESTAMP()-INTERVAL 1 SECOND WHERE task_id=?", first.ID)
	restart := schedulerDB(t)
	for range 8 {
		wg.Go(func() {
			if err := restart.Reap(ctx); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if !errors.Is(act(worker, l, d.Renew), d.ErrLeaseLost) {
				t.Error("lease revived")
			}
		})
	}
	wg.Wait()
	// All initial scans may skip a row locked by a concurrent renewal.
	for range 4 {
		wg.Go(func() {
			if err := restart.Reap(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	attempts, e := svc.Attempts(ctx, owner, first.ID)
	must(t, e)
	if len(attempts) != 1 || attempts[0].Status != "lost" || get(first.ID).Status != d.Pending {
		t.Fatal(attempts)
	}
	_, e = s.Register(ctx, other, reg)
	must(t, e)
	b := claim(other, d.NewID())
	if b == nil || b.Lease.FencingToken != 2 {
		t.Fatal(b)
	}
	stale := b.Lease
	stale.FencingToken = l.FencingToken
	for _, op := range []d.Action{d.Start, d.Renew, d.Release} {
		if !errors.Is(act(other, stale, op), d.ErrLeaseLost) || !errors.Is(act(worker, l, op), d.ErrLeaseLost) {
			t.Fatal("stale write", op)
		}
	}
	must(t, act(other, b.Lease, d.Release))
	if v := get(first.ID); v.Status != d.Failed || v.ErrorCode != "max_attempts_exceeded" {
		t.Fatal(v)
	}
	events, e := svc.Events(ctx, owner, first.ID, 0, 20)
	must(t, e)
	want := []string{"TaskCreated", "AttemptLeased", "AttemptStarted", "AttemptLost", "TaskRetrying", "AttemptLeased", "AttemptReleased", "TaskFailed"}
	var n int
	must(t, db.db.QueryRow("SELECT COUNT(*) FROM outbox_events o JOIN task_events e ON e.id=o.event_id WHERE e.task_id=?", first.ID).Scan(&n))
	if len(events) != len(want) || n != len(want) {
		t.Fatal("E19 events/outbox", events, n)
	}
	for i, v := range events {
		if v.Type != want[i] || v.Sequence != uint64(i+1) {
			t.Fatal(v)
		}
	}
	pending := create()
	exec("UPDATE tasks SET deadline_at=UTC_TIMESTAMP()-INTERVAL 1 SECOND WHERE id=?", pending.ID)
	if claim(other, d.NewID()) != nil {
		t.Fatal("expired claim")
	}
	must(t, db.Reap(ctx))
	if get(pending.ID).ErrorCode != "task_deadline_exceeded" {
		t.Fatal("deadline")
	}
	cancelled := create()
	c := claim(other, d.NewID())
	_, e = svc.Cancel(ctx, owner, cancelled.ID)
	must(t, e)
	if !errors.Is(act(other, c.Lease, d.Start), d.ErrTaskStateConflict) {
		t.Fatal("start after cancel")
	}
	must(t, act(other, c.Lease, d.Release))
	if get(cancelled.ID).Status != d.Cancelled {
		t.Fatal("cancel retried")
	}
	// E20: inject an attempt-number collision after the task UPDATE.
	fault := create()
	exec("INSERT INTO task_attempts(id,task_id,attempt_number,status,created_at) VALUES(?,?,1,'lost',UTC_TIMESTAMP())", d.NewID(), fault.ID)
	if _, err := s.Claim(ctx, other, d.NewID()); !errors.Is(err, d.ErrStorageUnavailable) {
		t.Fatal(err)
	}
	v := get(fault.ID)
	must(t, db.db.QueryRow("SELECT COUNT(*) FROM task_leases WHERE task_id=?", v.ID).Scan(&n))
	events, e = svc.Events(ctx, owner, v.ID, 0, 20)
	must(t, e)
	if v.Status != d.Pending || v.Version != fault.Version || v.FencingToken != 0 || v.CurrentAttemptID != nil || v.AttemptCount != 0 || n != 0 || len(events) != 1 {
		t.Fatal("partial claim", v)
	}
	exec("DELETE FROM task_attempts WHERE task_id=?", fault.ID)
	_, e = svc.Cancel(ctx, owner, fault.ID)
	must(t, e)
	var deadline time.Time
	must(t, db.db.QueryRow("SELECT UTC_TIMESTAMP(6)+INTERVAL 1 SECOND").Scan(&deadline))
	def.Policy.Deadline = &deadline
	active := create()
	a = claim(other, d.NewID())
	if a == nil || !a.Lease.ExpiresAt.Equal(deadline) {
		t.Fatal("deadline clipping", a)
	}
	must(t, act(other, a.Lease, d.Start))
	time.Sleep(1050 * time.Millisecond)
	must(t, restart.Reap(ctx))
	if get(active.ID).ErrorCode != "task_deadline_exceeded" {
		t.Fatal("active deadline")
	}
}
