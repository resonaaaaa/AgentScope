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

type stubExecStore struct {
	owner     string
	taskID    string
	attemptID string
	runID     string
	cpID      string
	effectID  string
	effectKey string
	effectOut []byte
	cpState   []byte
}

func (s *stubExecStore) GetExecutionSummary(_ context.Context, owner, taskID string) (d.ExecutionSummary, error) {
	if owner != s.owner || taskID != s.taskID {
		return d.ExecutionSummary{}, d.ErrTaskNotFound
	}
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	runID := s.runID
	w := "worker-1"
	return d.ExecutionSummary{
		ObservedAt: now,
		Task: d.ExecutionTaskSummary{
			TaskID:        s.taskID,
			AgentType:     "echo",
			AgentVersion:  "1",
			SchemaVersion: "1",
			Status:        d.Succeeded,
			Version:       3,
			AttemptCount:  1,
			CreatedAt:     now.Add(-time.Minute),
			UpdatedAt:     now,
			TraceID:       d.ParseTraceID("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"),
		},
		Attempts: []d.ExecutionAttemptSummary{{
			AttemptID:     s.attemptID,
			AttemptNumber: 1,
			Status:        "succeeded",
			WorkerID:      &w,
			RunID:         &runID,
			CreatedAt:     now.Add(-30 * time.Second),
			TraceID:       d.ParseTraceID("00-abcdef0123456789abcdef0123456789-00f067aa0ba902b7-01"),
		}},
	}, nil
}

func (s *stubExecStore) GetAttemptBinding(_ context.Context, owner, taskID, attemptID string) (ports.AttemptBinding, error) {
	if owner != s.owner || taskID != s.taskID || attemptID != s.attemptID {
		return ports.AttemptBinding{}, d.ErrTaskNotFound
	}
	return ports.AttemptBinding{
		OwnerID:   owner,
		TaskID:    taskID,
		AttemptID: attemptID,
		WorkerID:  "worker-1",
		RunID:     s.runID,
		Status:    "succeeded",
		Terminal:  true,
	}, nil
}

func (s *stubExecStore) GetCheckpointMetadata(_ context.Context, owner, taskID, checkpointID string) (d.CheckpointMetadata, error) {
	if owner != s.owner || taskID != s.taskID || checkpointID != s.cpID {
		return d.CheckpointMetadata{}, d.ErrTaskNotFound
	}
	sz := int64(len(s.cpState))
	return d.CheckpointMetadata{
		ID:               s.cpID,
		TaskID:           s.taskID,
		AttemptID:        s.attemptID,
		Sequence:         1,
		WorkerCapability: d.WorkerCapability{AgentType: "echo", AgentVersion: "1", SchemaVersion: "1"},
		StateBytes:       &sz,
		CreatedAt:        time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	}, nil
}

func (s *stubExecStore) GetCheckpointRawState(_ context.Context, owner, taskID, checkpointID string) ([]byte, error) {
	if owner != s.owner || taskID != s.taskID || checkpointID != s.cpID {
		return nil, d.ErrTaskNotFound
	}
	return s.cpState, nil
}

func (s *stubExecStore) ListEffects(_ context.Context, owner, taskID string, _ *ports.EffectCursor, _ int) ([]ports.EffectRecord, error) {
	if owner != s.owner || taskID != s.taskID {
		return nil, d.ErrTaskNotFound
	}
	return []ports.EffectRecord{{
		EffectID:    s.effectID,
		TaskID:      s.taskID,
		EffectKey:   s.effectKey,
		AttemptID:   s.attemptID,
		CreatedAt:   time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
		OutputBytes: int64(len(s.effectOut)),
	}}, nil
}

func (s *stubExecStore) GetEffectRaw(_ context.Context, owner, taskID, effectID string) (ports.EffectRaw, error) {
	if owner != s.owner || taskID != s.taskID || effectID != s.effectID {
		return ports.EffectRaw{}, d.ErrTaskNotFound
	}
	return ports.EffectRaw{EffectID: s.effectID, TaskID: s.taskID, EffectKey: s.effectKey, Output: s.effectOut}, nil
}

func (s *stubExecStore) ListEffectAccesses(_ context.Context, owner, taskID, effectID, _ string, _ uint64, _ int) ([]d.EffectAccessSummary, error) {
	if owner != s.owner || taskID != s.taskID {
		return nil, d.ErrTaskNotFound
	}
	if effectID != "" && effectID != s.effectID {
		return nil, d.ErrTaskNotFound
	}
	eid := s.effectID
	return []d.EffectAccessSummary{{
		AccessSeq: "1",
		TaskID:    s.taskID,
		AttemptID: s.attemptID,
		EffectID:  &eid,
		Action:    "record",
		Outcome:   "created",
		CreatedAt: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
	}}, nil
}

type stubRecReader struct {
	calls int
}

func (r *stubRecReader) InspectAttemptRun(_ context.Context, b ports.AttemptBinding, _ bool) (d.AttemptRunSummary, error) {
	r.calls++
	return d.AttemptRunSummary{
		AttemptID:       b.AttemptID,
		RunID:           b.RunID,
		RecordingState:  d.RecordingStateComplete,
		ThroughSequence: "5",
	}, nil
}

func (r *stubRecReader) ListRunEvents(_ context.Context, b ports.AttemptBinding, _, _ uint64, _ int) (d.RunEventsPage, error) {
	r.calls++
	return d.RunEventsPage{RunID: b.RunID, ThroughSequence: "5", Events: []d.RunEventSummary{}}, nil
}

func (r *stubRecReader) ListRunCalls(_ context.Context, b ports.AttemptBinding, _, _ uint64, _ *uint64, _ int) (d.RunCallsPage, error) {
	r.calls++
	return d.RunCallsPage{RunID: b.RunID, ThroughSequence: "5", Calls: []d.RunCallSummary{}}, nil
}

func (r *stubRecReader) GetRunEventRaw(_ context.Context, _ ports.AttemptBinding, _ uint64) ([]byte, error) {
	r.calls++
	return []byte(`{"api_key":"sk-secret123456","msg":"hello"}`), nil
}

func TestExecutionExplorerAuthIsolationAndPreviewSecurity(t *testing.T) {
	taskID := d.NewID()
	attemptID := d.NewID()
	cpID := d.NewID()
	effectID := d.NewID()

	store := &stubExecStore{
		owner:     "owner-a",
		taskID:    taskID,
		attemptID: attemptID,
		runID:     "run-1",
		cpID:      cpID,
		effectID:  effectID,
		effectKey: "order:123:token=sk-live1234567890",
		effectOut: []byte(`{"ok":true,"password":"top-secret-password","note":"visible"}`),
		cpState:   []byte(`{"step":2,"access_token":"secret-tok"}`),
	}
	recReader := &stubRecReader{}
	tokens := map[string]string{"tok-a": "owner-a", "tok-b": "owner-b"}

	// 1. Default preview disabled.
	execDisabled := application.NewExecutionService(store, recReader, application.DefaultPreviewPolicy(false), time.Now().UTC())
	hDisabled := httpapi.NewWithExecution(nil, execDisabled, tokens, new(application.Hub))

	// Cross-owner must get 404 without touching recording store.
	beforeCalls := recReader.calls
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID+"/attempts/"+attemptID+"/run", nil)
	req.Header.Set("Authorization", "Bearer tok-b")
	hDisabled.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-owner run: expected 404, got %d", rec.Code)
	}
	if recReader.calls != beforeCalls {
		t.Fatalf("recording store must not be queried on unauthorized owner")
	}

	// Preview disabled returns 403 preview_disabled.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/tasks/"+taskID+"/execution/preview",
		strings.NewReader(`{"resource_type":"effect","effect_id":"`+effectID+`","field":"output"}`))
	req.Header.Set("Authorization", "Bearer tok-a")
	hDisabled.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "preview_disabled") {
		t.Fatalf("expected 403 preview_disabled, got %d %s", rec.Code, rec.Body.String())
	}

	// ListEffects protects business_key containing credential pattern.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID+"/effects", nil)
	req.Header.Set("Authorization", "Bearer tok-a")
	hDisabled.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("effects: expected 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "sk-live1234567890") {
		t.Fatalf("effects list leaked credential in business_key_preview: %s", rec.Body.String())
	}

	// Execution summary returns parsed W3C trace IDs for task and attempt.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/tasks/"+taskID+"/execution", nil)
	req.Header.Set("Authorization", "Bearer tok-a")
	hDisabled.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("execution: expected 200, got %d", rec.Code)
	}
	var summary d.ExecutionSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if summary.Task.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || summary.Attempts[0].TraceID != "abcdef0123456789abcdef0123456789" {
		t.Fatalf("unexpected trace IDs: task=%s attempt=%s", summary.Task.TraceID, summary.Attempts[0].TraceID)
	}

	// 2. Preview enabled redacts credentials and truncates safely.
	policy := application.DefaultPreviewPolicy(true)
	policy.MaxOutputBytes = 40
	execEnabled := application.NewExecutionService(store, recReader, policy, time.Now().UTC())
	hEnabled := httpapi.NewWithExecution(nil, execEnabled, tokens, new(application.Hub))

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/v1/tasks/"+taskID+"/execution/preview",
		strings.NewReader(`{"resource_type":"effect","effect_id":"`+effectID+`","field":"output"}`))
	req.Header.Set("Authorization", "Bearer tok-a")
	hEnabled.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview enabled: expected 200, got %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store")
	}
	var prev d.PreviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &prev); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prev.Content, "top-secret-password") {
		t.Fatalf("preview leaked password: %s", prev.Content)
	}
	if !prev.Truncated || len(prev.Content) > 40 {
		t.Fatalf("expected truncated <= 40 bytes, got %+v", prev)
	}

	// 3. ParseTraceID rejects malformed and all-zero traceparents.
	for _, bad := range []string{"", "invalid", "ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", "00-00000000000000000000000000000000-00f067aa0ba902b7-01"} {
		if got := d.ParseTraceID(bad); got != "" {
			t.Fatalf("ParseTraceID(%q) = %q, want empty", bad, got)
		}
	}
}
