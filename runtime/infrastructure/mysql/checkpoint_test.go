package mysql

import (
	"errors"
	"sync"
	"testing"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestCheckpointMySQL(t *testing.T) {
	ctx := t.Context()
	db := schedulerDB(t)
	svc, s := application.New(db), application.NewScheduler(db)
	owner, worker := d.NewID(), d.NewID()
	reg := d.Registration{MaxConcurrency: 1, Capabilities: []d.WorkerCapability{{AgentType: owner, AgentVersion: "v1", SchemaVersion: "1"}}}
	task, _, err := svc.Create(ctx, owner, "", d.Definition{AgentType: owner, AgentVersion: "v1", Input: []byte("42")})
	must(t, err)
	start := func() d.Lease {
		t.Helper()
		_, err := s.Register(ctx, worker, reg)
		must(t, err)
		a, err := s.Claim(ctx, worker, d.NewID())
		must(t, err)
		if a == nil || a.Task.ID != task.ID {
			t.Fatal(a)
		}
		lease, err := s.Act(ctx, worker, a.Attempt.ID, a.Lease.FencingToken, d.Start)
		must(t, err)
		return lease
	}
	l := start()
	if l.ResumeCheckpointID != "" {
		t.Fatal(l)
	}
	load := func(id string) (*d.CheckpointSnapshot, error) {
		r, e := s.Recovery(ctx, worker, l.AttemptID, d.LoadCheckpoint, d.RecoveryRequest{FencingToken: l.FencingToken, CheckpointID: id})
		return r.Checkpoint, e
	}
	if cp, e := load(""); e != nil || cp != nil {
		t.Fatal(cp, e)
	}
	req := d.RecoveryRequest{FencingToken: l.FencingToken, RequestID: "step", State: []byte(`{"step":9007199254740993}`)}
	save := func(v d.RecoveryRequest) (*d.CheckpointSnapshot, error) {
		r, e := s.Recovery(ctx, worker, l.AttemptID, d.SaveCheckpoint, v)
		return r.Checkpoint, e
	}
	if _, e := s.Recovery(ctx, "foreign", l.AttemptID, d.SaveCheckpoint, req); !errors.Is(e, d.ErrLeaseLost) {
		t.Fatal(e)
	}
	// Inject a real constraint violation before committing both rows.
	err = db.schedule(ctx, func(tr tx) error {
		a, now, e := tr.assignment(ctx, task.ID, l.AttemptID, worker, false)
		if e != nil {
			return e
		}
		cp, e := tr.saveCheckpoint(ctx, a, now, req)
		if e != nil {
			return e
		}
		_, e = tr.ExecContext(ctx, "INSERT INTO task_checkpoint_payloads VALUES(?,?)", cp.ID, []byte("0"))
		return e
	})
	if err == nil {
		t.Fatal("fault not injected")
	}
	if cp, e := load(""); e != nil || cp != nil {
		t.Fatal("partial commit", cp, e)
	}
	first, e := save(req)
	must(t, e)
	if first.Sequence != 1 || first.ID == "" || first.AttemptID != l.AttemptID {
		t.Fatal(first)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			v := req
			if i%2 == 0 {
				v.RequestID = d.NewID()
			}
			cp, e := save(v)
			if e != nil || cp == nil || i%2 == 1 && cp.ID != first.ID {
				t.Error(cp, e)
			}
		})
	}
	wg.Wait()
	points, e := svc.Checkpoints(ctx, owner, task.ID, 0, 20)
	must(t, e)
	if len(points) != 7 {
		t.Fatal(points)
	}
	for i, p := range points {
		if p.Sequence != uint64(i+1) {
			t.Fatal(p)
		}
	}
	if _, e = svc.Checkpoints(ctx, "foreign", task.ID, 0, 10); !errors.Is(e, d.ErrTaskNotFound) {
		t.Fatal(e)
	}
	if e = svc.ClearCheckpoints(ctx, owner, task.ID); !errors.Is(e, d.ErrTaskStateConflict) {
		t.Fatal("active cleanup", e)
	}
	cp, e := load("")
	must(t, e)
	if cp.Sequence != 7 || string(cp.State) != string(req.State) {
		t.Fatal(cp)
	}
	conflict := req
	conflict.State = []byte("2")
	if _, e = save(conflict); !errors.Is(e, d.ErrIdempotencyConflict) {
		t.Fatal(e)
	}
	effect := d.RecoveryRequest{EffectKey: "mail:1", FencingToken: l.FencingToken, Output: []byte("42")}
	_, e = s.Recovery(ctx, worker, l.AttemptID, d.RecordEffect, effect)
	must(t, e)
	effect.Output = []byte("43")
	if _, e = s.Recovery(ctx, worker, l.AttemptID, d.RecordEffect, effect); !errors.Is(e, d.ErrIdempotencyConflict) {
		t.Fatal(e)
	}
	_, e = db.db.ExecContext(ctx, "UPDATE task_leases SET expires_at=UTC_TIMESTAMP()-INTERVAL 1 SECOND WHERE task_id=?", task.ID)
	must(t, e)
	for range 8 {
		wg.Go(func() {
			if _, err := save(req); !errors.Is(err, d.ErrLeaseLost) {
				t.Error("expired writer", err)
			}
		})
		wg.Go(func() {
			if err := db.Reap(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	must(t, db.Reap(ctx))
	must(t, svc.SelectCheckpoint(ctx, owner, task.ID, first.ID))
	worker = d.NewID()
	l = start()
	if l.ResumeCheckpointID != first.ID {
		t.Fatal(l)
	}
	if _, e = save(req); !errors.Is(e, d.ErrLeaseLost) {
		t.Fatal("old token", e)
	}
	effect.FencingToken = l.FencingToken
	effect.Output = nil
	out, e := s.Recovery(ctx, worker, l.AttemptID, d.LookupEffect, effect)
	must(t, e)
	if string(out.Output) != "42" {
		t.Fatal(out)
	}
	req.FencingToken = l.FencingToken
	next, e := save(req)
	must(t, e)
	if next.Sequence != 8 || next.AttemptID == first.AttemptID {
		t.Fatal(next)
	}
	replay, e := s.Act(ctx, worker, l.AttemptID, l.FencingToken, d.Start)
	must(t, e)
	if replay.ResumeCheckpointID != first.ID {
		t.Fatal("changed source")
	}
	_, e = db.db.ExecContext(ctx, "UPDATE task_checkpoint_payloads SET state='42' WHERE checkpoint_id=?", next.ID)
	must(t, e)
	if _, e = load(""); !errors.Is(e, d.ErrCheckpointCorrupt) {
		t.Fatal("silent fallback", e)
	}
	_, e = svc.Cancel(ctx, owner, task.ID)
	must(t, e)
	if _, e = save(req); !errors.Is(e, d.ErrTaskStateConflict) {
		t.Fatal(e)
	}
	_, e = s.Act(ctx, worker, l.AttemptID, l.FencingToken, d.Release)
	must(t, e)
	must(t, svc.ClearCheckpoints(ctx, owner, task.ID))
	var n int
	must(t, db.db.QueryRow("SELECT COUNT(*) FROM task_checkpoint_payloads WHERE checkpoint_id IN (?,?)", first.ID, next.ID).Scan(&n))
	if n != 0 {
		t.Fatal("payload leak")
	}
}
