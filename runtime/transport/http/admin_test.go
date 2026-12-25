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
	"github.com/resonaaaaa/AgentScope/runtime/ports"
	httpapi "github.com/resonaaaaa/AgentScope/runtime/transport/http"
)

type stubAdminStore struct {
	calls          int
	summary        d.WorkerPoolSummary
	workers        []d.WorkerSummary
	observedAt     time.Time
	detail         map[string]d.WorkerDetail
	attempts       map[string][]d.AdminAttemptSummary
	heartbeats     map[string][]ports.HeartbeatRecord
	drainFn        func(workerID, expectedRegID string) (d.DrainResult, error)
}

func (s *stubAdminStore) WorkerPoolSummary(context.Context) (d.WorkerPoolSummary, error) {
	s.calls++
	return s.summary, nil
}

func (s *stubAdminStore) ListWorkers(_ context.Context, status d.WorkerStatus, agentType, afterID string, limit int) (time.Time, []d.WorkerSummary, error) {
	s.calls++
	var out []d.WorkerSummary
	for _, w := range s.workers {
		if status != "" && w.Status != status {
			continue
		}
		if agentType != "" {
			matched := false
			for _, c := range w.Capabilities {
				if c.AgentType == agentType {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if afterID != "" && w.WorkerID <= afterID {
			continue
		}
		out = append(out, w)
		if len(out) >= limit {
			break
		}
	}
	return s.observedAt, out, nil
}

func (s *stubAdminStore) GetWorkerDetail(_ context.Context, workerID string) (d.WorkerDetail, error) {
	s.calls++
	if v, ok := s.detail[workerID]; ok {
		return v, nil
	}
	return d.WorkerDetail{}, d.ErrWorkerNotFound
}

func (s *stubAdminStore) ListWorkerAttempts(_ context.Context, workerID string, _ *ports.WorkerAttemptCursor, limit int) ([]d.AdminAttemptSummary, error) {
	s.calls++
	v, ok := s.attempts[workerID]
	if !ok {
		return nil, d.ErrWorkerNotFound
	}
	if len(v) > limit {
		return v[:limit], nil
	}
	return v, nil
}

func (s *stubAdminStore) ListWorkerHeartbeats(_ context.Context, workerID string, _ *ports.WorkerHeartbeatCursor, limit int, _ time.Duration) ([]ports.HeartbeatRecord, error) {
	s.calls++
	v, ok := s.heartbeats[workerID]
	if !ok {
		return nil, d.ErrWorkerNotFound
	}
	if len(v) > limit {
		return v[:limit], nil
	}
	return v, nil
}

func (s *stubAdminStore) DrainWorker(_ context.Context, workerID, expectedRegID string) (d.DrainResult, error) {
	s.calls++
	if s.drainFn != nil {
		return s.drainFn(workerID, expectedRegID)
	}
	return d.DrainResult{}, d.ErrWorkerNotFound
}

func TestWorkerAdminDisabledReturns404WithoutOwnerFallback(t *testing.T) {
	ownerCalled := false
	ownerHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ownerCalled = true
		w.WriteHeader(http.StatusUnauthorized)
	})
	h := httpapi.WithWorkerAdmin(ownerHandler, nil, nil)

	for _, path := range []string{
		"/v1/admin",
		"/v1/admin/worker-summary",
		"/v1/admin/workers",
		"/v1/admin/workers/worker-a",
		"/v1/admin/workers/worker-a/drain",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404, got %d", path, rec.Code)
		}
		if ownerCalled {
			t.Fatalf("%s: fell through to owner handler", path)
		}
		if rec.Header().Get("X-Request-ID") == "" {
			t.Fatalf("%s: missing X-Request-ID", path)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] != "not_found" {
			t.Fatalf("%s: unexpected body %s", path, rec.Body.String())
		}
	}
}

func TestWorkerAdminAuthPermissionsAndContract(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 123456000, time.UTC)
	runID := "run-001"
	summaryWorker := d.WorkerSummary{
		WorkerID:         "summary",
		RegistrationID:   "reg-summary-1",
		Status:           d.Active,
		RegisteredAt:     now.Add(-time.Minute),
		LastHeartbeatAt:  now.Add(-5 * time.Second),
		HeartbeatExpired: false,
		MaxConcurrency:   2,
		ActiveLeaseCount: 1,
		Capabilities:     []d.WorkerCapability{{AgentType: "echo", AgentVersion: "1", SchemaVersion: "1"}},
	}
	store := &stubAdminStore{
		observedAt: now,
		summary: d.WorkerPoolSummary{
			ObservedAt:  now,
			Total:       1,
			Active:      1,
			Idle:        0,
			Busy:        1,
			Draining:    0,
			Unavailable: 0,
		},
		workers: []d.WorkerSummary{summaryWorker},
		detail: map[string]d.WorkerDetail{
			"summary": {
				ObservedAt: now,
				Worker:     summaryWorker,
				Leases:     []d.AdminLeaseSummary{{TaskID: "task-1", AttemptID: "att-1", ExpiresAt: now.Add(20 * time.Second)}},
			},
		},
		attempts: map[string][]d.AdminAttemptSummary{
			"summary": {{
				TaskID:        "task-1",
				AttemptID:     "01950000-0000-7000-8000-000000000001",
				AttemptNumber: 1,
				Status:        "running",
				CreatedAt:     now.Add(-10 * time.Second),
				RunID:         &runID,
			}},
		},
		heartbeats: map[string][]ports.HeartbeatRecord{
			"summary": {{
				SeqID: 42,
				Sample: d.HeartbeatSample{
					ReceivedAt:     now.Add(-5 * time.Second),
					RegistrationID: "reg-summary-1",
					RegisteredAt:   now.Add(-time.Minute),
					Status:         d.Active,
				},
			}},
		},
		drainFn: func(workerID, expectedRegID string) (d.DrainResult, error) {
			if workerID != "summary" {
				return d.DrainResult{}, d.ErrWorkerNotFound
			}
			if expectedRegID != "reg-summary-1" {
				return d.DrainResult{}, d.ErrWorkerRegistrationChanged
			}
			draining := summaryWorker
			draining.Status = d.Draining
			return d.DrainResult{ObservedAt: now, Worker: draining, Changed: true}, nil
		},
	}

	adminSvc := application.NewWorkerAdmin(store, 24*time.Hour, now.Add(-time.Hour))
	operators := map[string]d.Operator{
		"op-read":  {ID: "viewer", Permissions: []string{d.PermissionWorkersRead}},
		"op-drain": {ID: "admin", Permissions: []string{d.PermissionWorkersRead, d.PermissionWorkersDrain}},
	}
	ownerFallback := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	h := httpapi.WithWorkerAdmin(ownerFallback, adminSvc, operators)

	t.Run("missing or non-operator token returns 401 before store access", func(t *testing.T) {
		before := store.calls
		for _, auth := range []string{"", "Bearer owner-tok", "Bearer worker-tok", "Basic abc"} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/v1/admin/worker-summary", nil)
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("auth=%q: expected 401, got %d", auth, rec.Code)
			}
			if rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("auth=%q: expected WWW-Authenticate Bearer", auth)
			}
		}
		if store.calls != before {
			t.Fatalf("expected 0 store calls on unauthorized requests, got %d", store.calls-before)
		}
	})

	t.Run("read-only operator forbidden on drain before store access", func(t *testing.T) {
		before := store.calls
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/admin/workers/summary/drain", strings.NewReader(`{"expected_registration_id":"reg-summary-1"}`))
		req.Header.Set("Authorization", "Bearer op-read")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
		if store.calls != before {
			t.Fatalf("expected 0 store calls on forbidden request, got %d", store.calls-before)
		}
	})

	t.Run("summary and worker named summary do not collide", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/admin/worker-summary", nil)
		req.Header.Set("Authorization", "Bearer op-read")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("summary: expected 200, got %d", rec.Code)
		}
		var sum d.WorkerPoolSummary
		if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
			t.Fatalf("decode summary: %v", err)
		}
		if sum.Total != 1 || len(sum.Permissions) != 1 || sum.Permissions[0] != d.PermissionWorkersRead {
			t.Fatalf("unexpected summary: %+v", sum)
		}

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/admin/workers/summary", nil)
		req.Header.Set("Authorization", "Bearer op-read")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("detail summary: expected 200, got %d", rec.Code)
		}
		rawDetail := rec.Body.String()
		for _, forbidden := range []string{"fencing_token", "owner_id", "claim_id", "error_message"} {
			if strings.Contains(rawDetail, forbidden) {
				t.Fatalf("detail leaked forbidden field %q: %s", forbidden, rawDetail)
			}
		}

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/v1/admin/workers/summary/drain", strings.NewReader(`{"expected_registration_id":"reg-summary-1"}`))
		req.Header.Set("Authorization", "Bearer op-drain")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("drain summary: expected 200, got %d (%s)", rec.Code, rec.Body.String())
		}
		var drainRes d.DrainResult
		if err := json.Unmarshal(rec.Body.Bytes(), &drainRes); err != nil || !drainRes.Changed || drainRes.Worker.Status != d.Draining {
			t.Fatalf("unexpected drain result: %s", rec.Body.String())
		}
	})

	t.Run("drain registration conflict and bad body", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/admin/workers/summary/drain", strings.NewReader(`{"expected_registration_id":"old-reg"}`))
		req.Header.Set("Authorization", "Bearer op-drain")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "worker_registration_changed") {
			t.Fatalf("expected 409 worker_registration_changed, got %d %s", rec.Code, rec.Body.String())
		}

		for _, badBody := range []string{`{}`, `{"expected_registration_id":"a","extra":1}`, `{"expected_registration_id":"a","expected_registration_id":"b"}`, `[]`} {
			rec = httptest.NewRecorder()
			req = httptest.NewRequest(http.MethodPost, "/v1/admin/workers/summary/drain", strings.NewReader(badBody))
			req.Header.Set("Authorization", "Bearer op-drain")
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
				t.Fatalf("body=%s: expected 400 invalid_request, got %d %s", badBody, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("list workers validates status limit and cursor binding", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/admin/workers?status=bogus", nil)
		req.Header.Set("Authorization", "Bearer op-read")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid status, got %d", rec.Code)
		}

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/admin/workers?cursor=not-valid", nil)
		req.Header.Set("Authorization", "Bearer op-read")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid cursor, got %d", rec.Code)
		}
	})

	t.Run("unknown worker returns 404 worker_not_found and offline/expired return distinct 409 codes", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/admin/workers/missing-worker", nil)
		req.Header.Set("Authorization", "Bearer op-read")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "worker_not_found") {
			t.Fatalf("expected 404 worker_not_found, got %d %s", rec.Code, rec.Body.String())
		}

		origDrain := store.drainFn
		defer func() { store.drainFn = origDrain }()

		store.drainFn = func(_, _ string) (d.DrainResult, error) {
			return d.DrainResult{}, d.ErrWorkerOffline
		}
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/v1/admin/workers/summary/drain", strings.NewReader(`{"expected_registration_id":"reg-summary-1"}`))
		req.Header.Set("Authorization", "Bearer op-drain")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "worker_offline") {
			t.Fatalf("expected 409 worker_offline, got %d %s", rec.Code, rec.Body.String())
		}

		store.drainFn = func(_, _ string) (d.DrainResult, error) {
			return d.DrainResult{}, d.ErrWorkerHeartbeatExpired
		}
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "/v1/admin/workers/summary/drain", strings.NewReader(`{"expected_registration_id":"reg-summary-1"}`))
		req.Header.Set("Authorization", "Bearer op-drain")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "worker_heartbeat_expired") {
			t.Fatalf("expected 409 worker_heartbeat_expired, got %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("attempts and heartbeats return expected schemas without sensitive fields", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/admin/workers/summary/attempts", nil)
		req.Header.Set("Authorization", "Bearer op-read")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("attempts: expected 200, got %d", rec.Code)
		}
		raw := rec.Body.String()
		for _, forbidden := range []string{"error_message", "fencing_token", "owner_id", "claim_id"} {
			if strings.Contains(raw, forbidden) {
				t.Fatalf("attempts leaked %q: %s", forbidden, raw)
			}
		}

		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, "/v1/admin/workers/summary/heartbeats", nil)
		req.Header.Set("Authorization", "Bearer op-read")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("heartbeats: expected 200, got %d", rec.Code)
		}
		var hbPage struct {
			Heartbeats          []d.HeartbeatSample `json:"heartbeats"`
			RetentionSeconds    int64               `json:"retention_seconds"`
			CollectionStartedAt time.Time           `json:"collection_started_at"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &hbPage); err != nil {
			t.Fatalf("decode heartbeats: %v", err)
		}
		if len(hbPage.Heartbeats) != 1 || hbPage.RetentionSeconds != 86400 || hbPage.CollectionStartedAt.IsZero() {
			t.Fatalf("unexpected heartbeats page: %+v", hbPage)
		}
	})
}
