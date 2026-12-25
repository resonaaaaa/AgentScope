package mysql

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestWorkerAdminQueriesHeartbeatsAndDrainMySQL(t *testing.T) {
	ctx := t.Context()
	db := schedulerDB(t)
	taskSvc := application.New(db)
	sched := application.NewScheduler(db)
	adminSvc := application.NewWorkerAdmin(db, application.DefaultHeartbeatRetention, time.Now().UTC())

	owner := d.NewID()
	agentA := "agent-a-" + d.NewID()[:8]
	agentB := "agent-b-" + d.NewID()[:8]
	w1ID := "w1-" + d.NewID()[:8]
	w2ID := "w2-" + d.NewID()[:8]
	w3ID := "w3-" + d.NewID()[:8]

	// Register w1 with multiple capabilities and concurrency=4, w2 idle, w3 to become expired.
	w1, err := sched.Register(ctx, w1ID, d.Registration{
		MaxConcurrency: 4,
		Capabilities: []d.WorkerCapability{
			{AgentType: agentA, AgentVersion: "1", SchemaVersion: "1"},
			{AgentType: agentB, AgentVersion: "2", SchemaVersion: "1"},
		},
	})
	must(t, err)
	if w1.RegistrationID == "" {
		t.Fatal("expected non-empty registration_id")
	}

	w2, err := sched.Register(ctx, w2ID, d.Registration{
		MaxConcurrency: 2,
		Capabilities: []d.WorkerCapability{
			{AgentType: agentB, AgentVersion: "2", SchemaVersion: "1"},
		},
	})
	must(t, err)

	w3, err := sched.Register(ctx, w3ID, d.Registration{
		MaxConcurrency: 1,
		Capabilities: []d.WorkerCapability{
			{AgentType: agentA, AgentVersion: "1", SchemaVersion: "1"},
		},
	})
	must(t, err)

	// Create two tasks and let w1 claim both (so w1 holds 2 active leases and 2 capabilities).
	for range 2 {
		_, _, err := taskSvc.Create(ctx, owner, "", d.Definition{
			AgentType: agentA, AgentVersion: "1", SchemaVersion: "1",
			Input: []byte(`{"k":1}`),
		})
		must(t, err)
	}
	claimKey1 := d.NewID()
	a1, err := sched.Claim(ctx, w1ID, claimKey1)
	must(t, err)
	if a1 == nil {
		t.Fatal("expected first claim for w1")
	}
	a2, err := sched.Claim(ctx, w1ID, d.NewID())
	must(t, err)
	if a2 == nil {
		t.Fatal("expected second claim for w1")
	}

	// Send real heartbeats for w1, and verify register does not create heartbeat rows.
	hb1, err := sched.Touch(ctx, w1ID, false)
	must(t, err)
	time.Sleep(10 * time.Millisecond)
	hb2, err := sched.Touch(ctx, w1ID, false)
	must(t, err)
	flushCtx, cancelFlush := context.WithTimeout(ctx, 3*time.Second)
	must(t, db.FlushHeartbeats(flushCtx))
	cancelFlush()

	// Expire w3 heartbeat without running MarkOffline yet (active + heartbeat_expired).
	_, err = db.db.ExecContext(ctx, "UPDATE workers SET last_heartbeat_at = TIMESTAMPADD(SECOND, -50, UTC_TIMESTAMP(6)) WHERE id = ?", w3ID)
	must(t, err)

	// 1. Verify WorkerPoolSummary identities.
	sum, err := adminSvc.Summary(ctx, d.Operator{ID: "ops", Permissions: []string{d.PermissionWorkersRead, d.PermissionWorkersDrain}})
	must(t, err)
	if sum.Total != sum.Active+sum.Draining+sum.Unavailable {
		t.Fatalf("pool summary total invariant broken: %+v", sum)
	}
	if sum.Active != sum.Idle+sum.Busy {
		t.Fatalf("pool summary active invariant broken: %+v", sum)
	}

	// 2. Verify ListWorkers with agent_type filter does not multiply capabilities x leases.
	page, err := adminSvc.ListWorkers(ctx, "", agentA, "", 10)
	must(t, err)
	foundW1 := false
	foundW3 := false
	for _, item := range page.Workers {
		switch item.WorkerID {
		case w1ID:
			foundW1 = true
			if item.ActiveLeaseCount != 2 {
				t.Fatalf("expected w1 active_lease_count=2, got %d", item.ActiveLeaseCount)
			}
			if len(item.Capabilities) != 2 {
				t.Fatalf("expected 2 capabilities for w1, got %d", len(item.Capabilities))
			}
			if item.HeartbeatExpired {
				t.Fatal("expected w1 heartbeat not expired")
			}
		case w3ID:
			foundW3 = true
			if item.Status != d.Active || !item.HeartbeatExpired {
				t.Fatalf("expected w3 active + heartbeat_expired, got status=%s expired=%v", item.Status, item.HeartbeatExpired)
			}
		}
	}
	if !foundW1 || !foundW3 {
		t.Fatalf("missing workers in agentA filter: w1=%v w3=%v", foundW1, foundW3)
	}

	// Verify pagination cursor binding rejects changed filter.
	page1, err := adminSvc.ListWorkers(ctx, "", agentA, "", 1)
	must(t, err)
	if len(page1.Workers) != 1 || page1.Next == "" {
		t.Fatalf("expected 1 worker and next_cursor, got len=%d next=%q", len(page1.Workers), page1.Next)
	}
	if _, err := adminSvc.ListWorkers(ctx, d.Active, agentA, page1.Next, 1); !errors.Is(err, d.ErrInvalidRequest) {
		t.Fatalf("expected invalid_request on filter mismatch cursor, got %v", err)
	}
	page2, err := adminSvc.ListWorkers(ctx, "", agentA, page1.Next, 1)
	must(t, err)
	if len(page2.Workers) != 1 || page2.Workers[0].WorkerID == page1.Workers[0].WorkerID {
		t.Fatalf("unexpected page2: %+v", page2.Workers)
	}

	// 3. Verify GetWorkerDetail matches active lease count and lease list.
	detail, err := adminSvc.GetWorker(ctx, w1ID)
	must(t, err)
	if detail.Worker.ActiveLeaseCount != 2 || len(detail.Leases) != 2 {
		t.Fatalf("expected 2 leases in detail, got count=%d len=%d", detail.Worker.ActiveLeaseCount, len(detail.Leases))
	}

	// 4. Verify ListAttempts & EXPLAIN uses idx_attempt_worker_created.
	attPage, err := adminSvc.ListAttempts(ctx, w1ID, "", 1)
	must(t, err)
	if len(attPage.Attempts) != 1 || attPage.Next == "" {
		t.Fatalf("expected 1 attempt with next cursor, got %+v", attPage)
	}
	attPage2, err := adminSvc.ListAttempts(ctx, w1ID, attPage.Next, 10)
	must(t, err)
	if len(attPage2.Attempts) != 1 || attPage2.Attempts[0].AttemptID == attPage.Attempts[0].AttemptID {
		t.Fatalf("unexpected second attempt page: %+v", attPage2)
	}
	var (
		expID, expSelect, expTable, expPart, expType, expPoss, expKey, expKeyLen, expRef, expRows, expFiltered, expExtra any
	)
	err = db.db.QueryRowContext(ctx,
		"EXPLAIN SELECT task_id, id, attempt_number, status, created_at FROM task_attempts WHERE worker_id = ? ORDER BY created_at DESC, id DESC LIMIT 20",
		w1ID,
	).Scan(&expID, &expSelect, &expTable, &expPart, &expType, &expPoss, &expKey, &expKeyLen, &expRef, &expRows, &expFiltered, &expExtra)
	must(t, err)
	if keyStr, _ := expKey.([]byte); !strings.Contains(string(keyStr), "idx_attempt_worker_created") {
		t.Fatalf("expected EXPLAIN to use idx_attempt_worker_created, got key=%s extra=%s", string(keyStr), expExtra)
	}

	// 5. Verify Heartbeat history contains only the 2 real heartbeats (not register).
	hbPage, err := adminSvc.ListHeartbeats(ctx, w1ID, "", 10)
	must(t, err)
	if len(hbPage.Heartbeats) != 2 {
		t.Fatalf("expected 2 heartbeat samples, got %d", len(hbPage.Heartbeats))
	}
	if !hbPage.Heartbeats[0].ReceivedAt.Equal(hb2.LastHeartbeatAt.UTC()) || !hbPage.Heartbeats[1].ReceivedAt.Equal(hb1.LastHeartbeatAt.UTC()) {
		t.Fatalf("unexpected heartbeat order/timestamps: %+v", hbPage.Heartbeats)
	}

	// Verify heartbeat cleanup deletes old records.
	_, err = db.db.ExecContext(ctx,
		"INSERT INTO worker_heartbeats(worker_id, registration_id, registered_at, status, received_at) VALUES(?,?,?,?,TIMESTAMPADD(HOUR, -30, UTC_TIMESTAMP(6)))",
		w1ID, w1.RegistrationID, w1.RegisteredAt.UTC(), "active",
	)
	must(t, err)
	deleted, err := db.CleanupHeartbeats(ctx, 24*time.Hour)
	must(t, err)
	if deleted < 1 {
		t.Fatalf("expected at least 1 expired heartbeat cleaned up, got %d", deleted)
	}

	// 6. M5.3.3 Remote Drain tests.
	// 6a. Expired heartbeat returns 409 worker_heartbeat_expired.
	if _, err := adminSvc.Drain(ctx, w3ID, w3.RegistrationID); !errors.Is(err, d.ErrWorkerHeartbeatExpired) {
		t.Fatalf("expected ErrWorkerHeartbeatExpired for w3, got %v", err)
	}
	// Mark w3 offline and verify ErrWorkerOffline.
	must(t, db.MarkOffline(ctx))
	if _, err := adminSvc.Drain(ctx, w3ID, w3.RegistrationID); !errors.Is(err, d.ErrWorkerOffline) {
		t.Fatalf("expected ErrWorkerOffline for w3, got %v", err)
	}

	// 6b. Wrong registration ID returns ErrWorkerRegistrationChanged.
	if _, err := adminSvc.Drain(ctx, w1ID, "stale-reg-id"); !errors.Is(err, d.ErrWorkerRegistrationChanged) {
		t.Fatalf("expected ErrWorkerRegistrationChanged, got %v", err)
	}

	// 6c. Valid drain transitions active -> draining without modifying last_heartbeat_at or leases, and does not write heartbeat history.
	beforeHB := hb2.LastHeartbeatAt.UTC()
	drainRes, err := adminSvc.Drain(ctx, w1ID, w1.RegistrationID)
	must(t, err)
	if !drainRes.Changed || drainRes.Worker.Status != d.Draining {
		t.Fatalf("expected changed=true draining, got %+v", drainRes)
	}
	if !drainRes.Worker.LastHeartbeatAt.Equal(beforeHB) {
		t.Fatalf("remote drain must not change last_heartbeat_at: before=%v after=%v", beforeHB, drainRes.Worker.LastHeartbeatAt)
	}
	if drainRes.Worker.ActiveLeaseCount != 2 {
		t.Fatalf("remote drain must preserve active leases, got %d", drainRes.Worker.ActiveLeaseCount)
	}

	// 6d. Repeat drain is idempotent (changed=false).
	drainRes2, err := adminSvc.Drain(ctx, w1ID, w1.RegistrationID)
	must(t, err)
	if drainRes2.Changed || drainRes2.Worker.Status != d.Draining {
		t.Fatalf("expected idempotent drain changed=false, got %+v", drainRes2)
	}

	// 6e. New claim on draining worker is rejected, while retrying existing claim_id recovers the prior assignment.
	if _, err := sched.Claim(ctx, w1ID, d.NewID()); !errors.Is(err, d.ErrWorkerUnavailable) {
		t.Fatalf("expected new claim rejected on draining worker, got %v", err)
	}
	recovered, err := sched.Claim(ctx, w1ID, claimKey1)
	must(t, err)
	if recovered == nil || recovered.Attempt.ID != a1.Attempt.ID {
		t.Fatalf("expected idempotent retry of prior claim to recover %s, got %+v", a1.Attempt.ID, recovered)
	}

	// 6f. Re-registering w2 changes registration_id; draining with old registration_id conflicts.
	oldReg2 := w2.RegistrationID
	w2New, err := sched.Register(ctx, w2ID, d.Registration{
		MaxConcurrency: 2,
		Capabilities:   []d.WorkerCapability{{AgentType: agentB, AgentVersion: "2", SchemaVersion: "1"}},
	})
	must(t, err)
	if w2New.RegistrationID == oldReg2 {
		t.Fatal("expected re-registration to issue a new registration_id")
	}
	if _, err := adminSvc.Drain(ctx, w2ID, oldReg2); !errors.Is(err, d.ErrWorkerRegistrationChanged) {
		t.Fatalf("expected ErrWorkerRegistrationChanged after re-register, got %v", err)
	}
}
