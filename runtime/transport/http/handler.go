// Package httpapi exposes the owner-scoped Runtime API.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"go.opentelemetry.io/otel/trace"
)

type identityKey struct{}

type handler struct{ service *application.Service }

type endpoint func(http.ResponseWriter, *http.Request, string) (int, any, error)

func authenticated(mux *http.ServeMux, tokens map[string]string) http.Handler {
	identities := make(map[string]string, len(tokens))
	for token, owner := range tokens {
		if token != "" && owner != "" {
			identities[token] = owner
		}
	}
	return bearer(mux, identities)
}

func New(service *application.Service, tokens map[string]string) http.Handler {
	return NewWithHub(service, tokens, new(application.Hub))
}

func NewWithHub(service *application.Service, tokens map[string]string, hub *application.Hub) http.Handler {
	return NewWithExecution(service, nil, tokens, hub)
}

func NewWithExecution(service *application.Service, exec *application.ExecutionService, tokens map[string]string, hub *application.Hub) http.Handler {
	h := handler{service}
	mux := http.NewServeMux()
	mux.HandleFunc(streamRoute, stream(service, hub))
	mux.HandleFunc("POST /v1/tasks", serve(h.create))
	mux.HandleFunc("GET /v1/tasks", serve(h.list))
	mux.HandleFunc("GET /v1/tasks/{id}", serve(h.get))
	mux.HandleFunc("POST /v1/tasks/{id}/cancel", serve(h.cancel))
	mux.HandleFunc("GET /v1/tasks/{id}/attempts", serve(h.attempts))
	mux.HandleFunc("GET /v1/tasks/{id}/result", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		v, err := service.Result(r.Context(), owner, r.PathValue("id"))
		return 200, v, err
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/checkpoints", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		var after uint64
		if raw := r.URL.Query().Get("after"); raw != "" {
			n, err := strconv.ParseUint(raw, 10, 64)
			if err != nil {
				return 0, nil, d.ErrInvalidTaskInput
			}
			after = n
		}
		v, err := service.Checkpoints(r.Context(), owner, r.PathValue("id"), after, limit(r))
		return 200, map[string]any{"checkpoints": v}, err
	}))
	mux.HandleFunc("POST /v1/tasks/{id}/checkpoints/{checkpoint}/select", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		return 204, nil, service.SelectCheckpoint(r.Context(), owner, r.PathValue("id"), r.PathValue("checkpoint"))
	}))
	mux.HandleFunc("DELETE /v1/tasks/{id}/checkpoints", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		return 204, nil, service.ClearCheckpoints(r.Context(), owner, r.PathValue("id"))
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/events", serve(h.events))
	registerExecutionRoutes(mux, exec)
	return authenticated(mux, tokens)
}

func bearer(mux *http.ServeMux, identities map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		r, span := telemetry.Server(r, pattern)
		defer span.End()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Request-ID", d.NewID())
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		owner := identities[token]
		if !ok || owner == "" || len(r.Header.Values("Authorization")) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			fail(w, d.ErrUnauthorized)
			return
		}
		if pattern == streamRoute {
			mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, owner)))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(context.WithValue(ctx, identityKey{}, owner)))
	})
}

func classify(err error) (int, error) {
	for _, v := range []struct {
		kind   error
		status int
	}{
		{d.ErrCheckpointNotFound, 404}, {d.ErrCheckpointCorrupt, 409}, {d.ErrEffectCorrupt, 409},
		{d.ErrWorkerUnavailable, 409}, {d.ErrLeaseLost, 409},
		{d.ErrWorkerNotFound, 404}, {d.ErrNotFound, 404}, {d.ErrInvalidRequest, 400},
		{d.ErrWorkerRegistrationChanged, 409}, {d.ErrWorkerOffline, 409}, {d.ErrWorkerHeartbeatExpired, 409},
		{d.ErrRecordingDisabled, 503}, {d.ErrRecordingUnavailable, 503}, {d.ErrRecordingCorrupt, 409},
		{d.ErrRecordingBudgetExceeded, 409}, {d.ErrWindowInvalid, 409},
		{d.ErrPreviewDisabled, 403}, {d.ErrPreviewRejected, 422},
		{d.ErrMetricsUnavailable, 503}, {d.ErrMetricsNotConfigured, 503},
		{d.ErrTaskNotFound, 404}, {d.ErrInvalidTaskInput, 400}, {d.ErrTaskStateConflict, 409}, {d.ErrIdempotencyConflict, 409}, {d.ErrUnauthorized, 401}, {d.ErrForbidden, 403}, {d.ErrStorageUnavailable, 503},
	} {
		if errors.Is(err, v.kind) {
			return v.status, v.kind
		}
	}
	return 500, d.ErrInternal
}

func fail(w http.ResponseWriter, err error) {
	status, kind := classify(err)
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": kind.Error(), "request_id": w.Header().Get("X-Request-ID")})
}

func serve(fn endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		owner := r.Context().Value(identityKey{}).(string)
		code, data, err := fn(w, r, owner)
		id := r.PathValue("id")
		if v, ok := data.(d.Task); ok && v.ID != "" {
			id = v.ID
		}
		if err != nil {
			telemetry.Failed(r.Context())
			code, _ = classify(err)
			fail(w, err)
		} else {
			w.WriteHeader(code)
			if code != http.StatusNoContent {
				json.NewEncoder(w).Encode(data)
			}
		}
		if strings.HasPrefix(r.Pattern, "POST /v1/worker/attempts/") {
			telemetry.Attr(r.Context(), "attempt.id", id)
		} else {
			telemetry.Attr(r.Context(), "task.id", id)
		}
		sc := trace.SpanContextFromContext(r.Context())
		slog.Info("runtime request", "trace_id", sc.TraceID().String(), "span_id", sc.SpanID().String(), "request_id", w.Header().Get("X-Request-ID"), "principal_id", owner, "resource_id", id, "route", r.Pattern, "status", code)
	}
}

func (h handler) create(w http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
	key := r.Header.Get("Idempotency-Key")
	if keys := r.Header.Values("Idempotency-Key"); len(keys) > 1 || len(keys) == 1 && key == "" {
		return 0, nil, d.ErrInvalidTaskInput
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil || !utf8.Valid(raw) {
		return 0, nil, d.ErrInvalidTaskInput
	}
	parsed, ok := jsonvalue.Parse(raw, false)
	obj, isObj := parsed.(map[string]any)
	if !ok || !isObj {
		return 0, nil, d.ErrInvalidTaskInput
	}
	for k, v := range obj {
		if k != strings.ToLower(k) || v == nil {
			return 0, nil, d.ErrInvalidTaskInput
		}
	}
	if value, ok := obj["execution_policy"]; ok {
		policy, ok := value.(map[string]any)
		if !ok {
			return 0, nil, d.ErrInvalidTaskInput
		}
		for k, v := range policy {
			if k != strings.ToLower(k) || v == nil || ((k == "max_attempts" || k == "timeout_seconds") && (v == json.Number("0") || v == json.Number("-0"))) {
				return 0, nil, d.ErrInvalidTaskInput
			}
		}
	}
	var req d.Definition
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil {
		return 0, nil, d.ErrInvalidTaskInput
	}
	task, created, err := h.service.Create(r.Context(), owner, key, req)
	code := http.StatusOK
	if created {
		code = http.StatusCreated
	}
	return code, task, err
}

func (h handler) get(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
	task, err := h.service.Get(r.Context(), owner, r.PathValue("id"))
	return 200, task, err
}

func (h handler) cancel(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
	task, err := h.service.Cancel(r.Context(), owner, r.PathValue("id"))
	return 200, task, err
}

func limit(r *http.Request) int {
	if !r.URL.Query().Has("limit") {
		return 20
	}
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil {
		return 0
	}
	return n
}

func (h handler) list(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
	q := r.URL.Query()
	page, err := h.service.List(r.Context(), owner, d.TaskStatus(q.Get("status")), q.Get("cursor"), limit(r))
	return 200, page, err
}

func (h handler) events(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
	var after uint64
	if r.URL.Query().Has("after") {
		n, err := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		if err != nil {
			return 0, nil, d.ErrInvalidTaskInput
		}
		after = n
	}
	events, err := h.service.Events(r.Context(), owner, r.PathValue("id"), after, limit(r))
	return 200, map[string]any{"events": events}, err
}

func (h handler) attempts(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
	attempts, err := h.service.Attempts(r.Context(), owner, r.PathValue("id"))
	return 200, map[string]any{"attempts": attempts}, err
}
