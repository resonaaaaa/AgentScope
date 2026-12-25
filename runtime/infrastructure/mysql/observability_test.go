package mysql

import (
	"errors"
	"testing"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestObservabilitySnapshotAndOutboxLagMySQL(t *testing.T) {
	ctx := t.Context()
	db := schedulerDB(t)
	taskSvc := application.New(db)
	sched := application.NewScheduler(db)

	health := db.CheckMySQLHealth(ctx)
	if health.Status != "healthy" {
		t.Fatalf("expected healthy mysql check, got %+v", health)
	}

	owner := d.NewID()
	agentType := "obs-" + d.NewID()[:8]
	wID := "w-obs-" + d.NewID()[:8]
	_, err := sched.Register(ctx, wID, d.Registration{
		MaxConcurrency: 4,
		Capabilities:   []d.WorkerCapability{{AgentType: agentType, AgentVersion: "1", SchemaVersion: "1"}},
	})
	must(t, err)

	_, _, err = taskSvc.Create(ctx, owner, "", d.Definition{
		AgentType: agentType, AgentVersion: "1", SchemaVersion: "1",
		Input: []byte(`{"obs":true}`),
	})
	must(t, err)

	snap, err := db.GetObservabilitySnapshot(ctx)
	must(t, err)
	if !snap.WorkerPool.Available || snap.WorkerPool.ActiveWorkers < 1 || snap.WorkerPool.TotalSlots < 4 {
		t.Fatalf("unexpected worker pool snapshot: %+v", snap.WorkerPool)
	}
	if !snap.Outbox.Available || snap.Outbox.Pending+snap.Outbox.Claimed+snap.Outbox.Failed != snap.Outbox.UndeliveredTotal {
		t.Fatalf("outbox grouped sum invariant violated: %+v", snap.Outbox)
	}

	batch, err := db.ClaimEvents(ctx, 16)
	must(t, err)
	if len(batch) == 0 {
		t.Fatal("expected at least 1 claimed outbox event")
	}
	lag, hasLag, err := db.SettleEventWithLag(ctx, batch[0], true)
	must(t, err)
	if !hasLag || lag < 0 {
		t.Fatalf("expected valid delivery lag on committed settlement, got lag=%v hasLag=%v", lag, hasLag)
	}
	// Duplicate settle must fail with ErrStaleClaim and not return lag.
	if _, _, err := db.SettleEventWithLag(ctx, batch[0], true); !errors.Is(err, ErrStaleClaim) {
		t.Fatalf("expected ErrStaleClaim on duplicate settlement, got %v", err)
	}
}
