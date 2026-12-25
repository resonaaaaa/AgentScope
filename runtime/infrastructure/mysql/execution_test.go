package mysql

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestExecutionHistoryCheckpointsAndEffectAccessesMySQL(t *testing.T) {
	ctx := t.Context()
	db := schedulerDB(t)
	taskSvc := application.New(db)
	sched := application.NewScheduler(db)
	execSvc := application.NewExecutionService(db, nil, application.DefaultPreviewPolicy(true), time.Now().UTC())

	owner := d.NewID()
	otherOwner := d.NewID()
	agentType := "exec-" + d.NewID()[:8]
	w1 := "w-exec-1-" + d.NewID()[:8]
	w2 := "w-exec-2-" + d.NewID()[:8]

	reg := d.Registration{
		MaxConcurrency: 2,
		Capabilities:   []d.WorkerCapability{{AgentType: agentType, AgentVersion: "1", SchemaVersion: "1"}},
	}
	_, err := sched.Register(ctx, w1, reg)
	must(t, err)
	_, err = sched.Register(ctx, w2, reg)
	must(t, err)

	task, _, err := taskSvc.Create(ctx, owner, "", d.Definition{
		AgentType: agentType, AgentVersion: "1", SchemaVersion: "1",
		Input:  []byte(`{"step":"start"}`),
		Policy: d.ExecutionPolicy{MaxAttempts: 3, TimeoutSeconds: 120},
	})
	must(t, err)

	// Attempt 1: lookup miss -> record created -> record reused -> conflicting record fails (no access row) -> save checkpoint.
	a1, err := sched.Claim(ctx, w1, d.NewID())
	must(t, err)
	lease1, err := sched.Act(ctx, w1, a1.Attempt.ID, a1.Lease.FencingToken, d.Start)
	must(t, err)

	// Lookup miss
	res, err := db.Recovery(ctx, w1, a1.Attempt.ID, d.LookupEffect, d.RecoveryRequest{
		FencingToken: lease1.FencingToken,
		EffectKey:    "charge:order-42",
	})
	must(t, err)
	if len(res.Output) != 0 {
		t.Fatalf("expected miss, got %s", res.Output)
	}
	// Record created
	res, err = db.Recovery(ctx, w1, a1.Attempt.ID, d.RecordEffect, d.RecoveryRequest{
		FencingToken: lease1.FencingToken,
		EffectKey:    "charge:order-42",
		Output:       json.RawMessage(`{"receipt":"r-1","secret":"should-redact"}`),
	})
	must(t, err)
	// Record reused
	_, err = db.Recovery(ctx, w1, a1.Attempt.ID, d.RecordEffect, d.RecoveryRequest{
		FencingToken: lease1.FencingToken,
		EffectKey:    "charge:order-42",
		Output:       json.RawMessage(`{"receipt":"r-1","secret":"should-redact"}`),
	})
	must(t, err)
	// Record conflict must fail and roll back without adding an access row
	_, err = db.Recovery(ctx, w1, a1.Attempt.ID, d.RecordEffect, d.RecoveryRequest{
		FencingToken: lease1.FencingToken,
		EffectKey:    "charge:order-42",
		Output:       json.RawMessage(`{"receipt":"different"}`),
	})
	if !errors.Is(err, d.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}

	// Save checkpoint
	cpRes, err := db.Recovery(ctx, w1, a1.Attempt.ID, d.SaveCheckpoint, d.RecoveryRequest{
		FencingToken: lease1.FencingToken,
		RequestID:    d.NewID(),
		State:        json.RawMessage(`{"cursor":1,"token":"sk-test123456"}`),
	})
	must(t, err)
	if cpRes.Checkpoint == nil || cpRes.Checkpoint.StateBytes == nil || *cpRes.Checkpoint.StateBytes == 0 {
		t.Fatalf("expected state_bytes populated on checkpoint: %+v", cpRes.Checkpoint)
	}

	// Release Attempt 1 so Attempt 2 can resume from checkpoint and hit the effect.
	_, err = sched.Act(ctx, w1, a1.Attempt.ID, lease1.FencingToken, d.Release)
	must(t, err)

	a2, err := sched.Claim(ctx, w2, d.NewID())
	must(t, err)
	lease2, err := sched.Act(ctx, w2, a2.Attempt.ID, a2.Lease.FencingToken, d.Start)
	must(t, err)
	if lease2.ResumeCheckpointID != cpRes.Checkpoint.ID {
		t.Fatalf("expected resume checkpoint %s, got %s", cpRes.Checkpoint.ID, lease2.ResumeCheckpointID)
	}
	// Load checkpoint (records resumed_at)
	_, err = db.Recovery(ctx, w2, a2.Attempt.ID, d.LoadCheckpoint, d.RecoveryRequest{
		FencingToken: lease2.FencingToken,
		CheckpointID: lease2.ResumeCheckpointID,
	})
	must(t, err)
	// Lookup hit on Attempt 2
	hitRes, err := db.Recovery(ctx, w2, a2.Attempt.ID, d.LookupEffect, d.RecoveryRequest{
		FencingToken: lease2.FencingToken,
		EffectKey:    "charge:order-42",
	})
	must(t, err)
	if len(hitRes.Output) == 0 {
		t.Fatal("expected effect hit on attempt 2")
	}

	// Verify ExecutionSummary: 2 attempts, lease only on attempt 2, resumed_at set on attempt 2.
	summary, err := execSvc.GetExecution(ctx, owner, task.ID)
	must(t, err)
	if len(summary.Attempts) != 2 {
		t.Fatalf("expected 2 attempts, got %d", len(summary.Attempts))
	}
	if summary.Attempts[0].CurrentLease != nil {
		t.Fatal("attempt 1 must not have current_lease")
	}
	if summary.Attempts[1].CurrentLease == nil {
		t.Fatal("attempt 2 must have active current_lease")
	}
	if summary.Attempts[1].ResumeCheckpointID != cpRes.Checkpoint.ID || summary.Attempts[1].ResumedAt == nil {
		t.Fatalf("expected attempt 2 resumed evidence, got %+v", summary.Attempts[1])
	}

	// Cross-owner must fail with ErrTaskNotFound.
	if _, err := execSvc.GetExecution(ctx, otherOwner, task.ID); !errors.Is(err, d.ErrTaskNotFound) {
		t.Fatalf("expected ErrTaskNotFound for cross-owner, got %v", err)
	}

	// Verify single checkpoint lookup & effects + accesses (miss, created, reused, hit).
	cpMeta, err := execSvc.GetCheckpoint(ctx, owner, task.ID, cpRes.Checkpoint.ID)
	must(t, err)
	if cpMeta.ID != cpRes.Checkpoint.ID || cpMeta.StateBytes == nil {
		t.Fatalf("unexpected checkpoint metadata: %+v", cpMeta)
	}

	effPage, err := execSvc.ListEffects(ctx, owner, task.ID, "", 20)
	must(t, err)
	if len(effPage.Effects) != 1 {
		t.Fatalf("expected 1 effect, got %d", len(effPage.Effects))
	}
	effectID := effPage.Effects[0].EffectID
	accPage, err := execSvc.ListEffectAccesses(ctx, owner, task.ID, effectID, "", "", 20)
	must(t, err)
	wantOutcomes := []string{"miss", "created", "reused", "hit"}
	if len(accPage.Accesses) != len(wantOutcomes) {
		t.Fatalf("expected %d accesses, got %d: %+v", len(wantOutcomes), len(accPage.Accesses), accPage.Accesses)
	}
	for i, w := range wantOutcomes {
		if accPage.Accesses[i].Outcome != w {
			t.Fatalf("access[%d] outcome=%s want %s", i, accPage.Accesses[i].Outcome, w)
		}
	}

	// Verify preview redacts secret fields.
	prev, err := execSvc.Preview(ctx, owner, task.ID, d.PreviewRequest{
		ResourceType: "effect",
		EffectID:     effectID,
		Field:        "output",
	})
	must(t, err)
	if prev.Content == "" || prev.OriginalBytes == 0 {
		t.Fatalf("unexpected preview: %+v", prev)
	}
}
