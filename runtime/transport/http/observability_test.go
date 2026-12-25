package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	httpapi "github.com/resonaaaaa/AgentScope/runtime/transport/http"
)

type stubObsStore struct {
	mysqlHealth d.ComponentHealth
	snapshot    d.ObservabilitySnapshot
	snapErr     error
}

func (s *stubObsStore) CheckMySQLHealth(context.Context) d.ComponentHealth { return s.mysqlHealth }
func (s *stubObsStore) GetObservabilitySnapshot(context.Context) (d.ObservabilitySnapshot, error) {
	return s.snapshot, s.snapErr
}

func TestAdminSessionAndObservabilityPermissions(t *testing.T) {
	now := time.Date(2026, 12, 25, 19, 0, 0, 0, time.UTC)
	util := 0.5
	age := 1.25
	obsStore := &stubObsStore{
		mysqlHealth: d.ComponentHealth{Status: "healthy", CheckedAt: now},
		snapshot: d.ObservabilitySnapshot{
			ObservedAt: now,
			Scope:      "deployment",
			WorkerPool: d.WorkerPoolCapacitySnapshot{
				Available:     true,
				ActiveWorkers: 2,
				TotalSlots:    4,
				UsedSlots:     2,
				Utilization:   &util,
			},
			Outbox: d.OutboxBacklogSnapshot{
				Available:               true,
				Pending:                 1,
				Claimed:                 0,
				Failed:                  0,
				UndeliveredTotal:        1,
				OldestPendingAgeSeconds: &age,
			},
		},
	}
	obsSvc := application.NewObservabilityService(obsStore, nil, &application.Dispatcher{}, func(context.Context) error { return nil })
	adminSvc := application.NewWorkerAdmin(&stubAdminStore{observedAt: now}, 24*time.Hour, now)
	operators := map[string]d.Operator{
		"tok-obs":     {ID: "obs-only", Permissions: []string{d.PermissionObservabilityRead}},
		"tok-workers": {ID: "workers-only", Permissions: []string{d.PermissionWorkersRead}},
	}
	h := httpapi.WithAdmin(http.NotFoundHandler(), adminSvc, obsSvc, operators)

	// 1. GET /v1/admin/session succeeds for any authenticated operator and returns permissions.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/session", nil)
	req.Header.Set("Authorization", "Bearer tok-obs")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("session: expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	var sess struct {
		OperatorID  string   `json:"operator_id"`
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sess); err != nil || sess.OperatorID != "obs-only" || len(sess.Permissions) != 1 || sess.Permissions[0] != d.PermissionObservabilityRead {
		t.Fatalf("unexpected session body: %s", rec.Body.String())
	}

	// 2. obs-only operator can read health and snapshot, but is forbidden from workers endpoints.
	for _, path := range []string{"/v1/admin/observability/health", "/v1/admin/observability/snapshot"} {
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer tok-obs")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d %s", path, rec.Code, rec.Body.String())
		}
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/admin/worker-summary", nil)
	req.Header.Set("Authorization", "Bearer tok-obs")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("obs-only on worker-summary: expected 403, got %d", rec.Code)
	}

	// 3. workers-only operator is forbidden from observability endpoints.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/admin/observability/health", nil)
	req.Header.Set("Authorization", "Bearer tok-workers")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("workers-only on observability/health: expected 403, got %d", rec.Code)
	}

	// 4. Invalid group/window -> 400; unconfigured Prometheus -> 503 metrics_not_configured.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/admin/observability/metrics?group=invalid&window=15m", nil)
	req.Header.Set("Authorization", "Bearer tok-obs")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid group: expected 400, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/admin/observability/metrics?group=tasks&window=5m", nil)
	req.Header.Set("Authorization", "Bearer tok-obs")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid window: expected 400, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/admin/observability/metrics?group=tasks&window=15m", nil)
	req.Header.Set("Authorization", "Bearer tok-obs")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "metrics_not_configured") {
		t.Fatalf("unconfigured metrics: expected 503 metrics_not_configured, got %d %s", rec.Code, rec.Body.String())
	}
}
