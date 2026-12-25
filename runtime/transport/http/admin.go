package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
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

type operatorKey struct{}

type adminEndpoint func(http.ResponseWriter, *http.Request, d.Operator) (int, any, error)

// WithWorkerAdmin isolates /v1/admin/* behind operator authentication.
// Kept for backwards compatibility; delegates to WithAdmin without observability routes.
func WithWorkerAdmin(next http.Handler, admin *application.WorkerAdminService, operators map[string]d.Operator) http.Handler {
	return WithAdmin(next, admin, nil, operators)
}

// WithAdmin isolates /v1/admin/session, /v1/admin/worker-summary, /v1/admin/workers*,
// and /v1/admin/observability/* behind operator authentication.
func WithAdmin(
	next http.Handler,
	admin *application.WorkerAdminService,
	obs *application.ObservabilityService,
	operators map[string]d.Operator,
) http.Handler {
	outer := http.NewServeMux()
	if (admin == nil && obs == nil) || len(operators) == 0 {
		disabled := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Request-ID", d.NewID())
			fail(w, d.ErrNotFound)
		})
		outer.Handle("/v1/admin", disabled)
		outer.Handle("/v1/admin/", disabled)
		outer.Handle("/", next)
		return outer
	}

	identities := make(map[string]d.Operator, len(operators))
	for token, op := range operators {
		if token != "" && op.ID != "" {
			identities[token] = d.Operator{ID: op.ID, Permissions: slices.Clone(op.Permissions)}
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/session", serveAdmin("", func(_ http.ResponseWriter, _ *http.Request, op d.Operator) (int, any, error) {
		perms := slices.Clone(op.Permissions)
		if perms == nil {
			perms = []string{}
		}
		return http.StatusOK, map[string]any{
			"operator_id": op.ID,
			"permissions": perms,
		}, nil
	}))
	if admin != nil {
		mux.HandleFunc("GET /v1/admin/worker-summary", serveAdmin(d.PermissionWorkersRead, func(_ http.ResponseWriter, r *http.Request, op d.Operator) (int, any, error) {
			v, err := admin.Summary(r.Context(), op)
			return http.StatusOK, v, err
		}))
		mux.HandleFunc("GET /v1/admin/workers", serveAdmin(d.PermissionWorkersRead, func(_ http.ResponseWriter, r *http.Request, _ d.Operator) (int, any, error) {
			lim, err := adminLimit(r)
			if err != nil {
				return 0, nil, err
			}
			q := r.URL.Query()
			v, err := admin.ListWorkers(r.Context(), d.WorkerStatus(q.Get("status")), q.Get("agent_type"), q.Get("cursor"), lim)
			return http.StatusOK, v, err
		}))
		mux.HandleFunc("GET /v1/admin/workers/{workerID}", serveAdmin(d.PermissionWorkersRead, func(_ http.ResponseWriter, r *http.Request, _ d.Operator) (int, any, error) {
			v, err := admin.GetWorker(r.Context(), r.PathValue("workerID"))
			return http.StatusOK, v, err
		}))
		mux.HandleFunc("GET /v1/admin/workers/{workerID}/attempts", serveAdmin(d.PermissionWorkersRead, func(_ http.ResponseWriter, r *http.Request, _ d.Operator) (int, any, error) {
			lim, err := adminLimit(r)
			if err != nil {
				return 0, nil, err
			}
			v, err := admin.ListAttempts(r.Context(), r.PathValue("workerID"), r.URL.Query().Get("cursor"), lim)
			return http.StatusOK, v, err
		}))
		mux.HandleFunc("GET /v1/admin/workers/{workerID}/heartbeats", serveAdmin(d.PermissionWorkersRead, func(_ http.ResponseWriter, r *http.Request, _ d.Operator) (int, any, error) {
			lim, err := adminLimit(r)
			if err != nil {
				return 0, nil, err
			}
			v, err := admin.ListHeartbeats(r.Context(), r.PathValue("workerID"), r.URL.Query().Get("cursor"), lim)
			return http.StatusOK, v, err
		}))
		mux.HandleFunc("POST /v1/admin/workers/{workerID}/drain", serveAdmin(d.PermissionWorkersDrain, func(w http.ResponseWriter, r *http.Request, op d.Operator) (int, any, error) {
			var req struct {
				ExpectedRegistrationID string `json:"expected_registration_id"`
			}
			if !adminBody(w, r, &req) {
				return 0, nil, d.ErrInvalidRequest
			}
			workerID := r.PathValue("workerID")
			res, err := admin.Drain(r.Context(), workerID, req.ExpectedRegistrationID)
			reqID := w.Header().Get("X-Request-ID")
			if err != nil {
				_, kind := classify(err)
				slog.Info("worker admin drain",
					"request_id", reqID,
					"operator_id", op.ID,
					"worker_id", workerID,
					"expected_registration_id", req.ExpectedRegistrationID,
					"result", kind.Error(),
				)
				return 0, nil, err
			}
			prevStatus := d.Draining
			if res.Changed {
				prevStatus = d.Active
			}
			slog.Info("worker admin drain",
				"request_id", reqID,
				"operator_id", op.ID,
				"worker_id", workerID,
				"expected_registration_id", req.ExpectedRegistrationID,
				"previous_status", prevStatus,
				"status", res.Worker.Status,
				"changed", res.Changed,
				"result", "ok",
			)
			return http.StatusOK, res, nil
		}))
	}
	if obs != nil {
		mux.HandleFunc("GET /v1/admin/observability/health", serveAdmin(d.PermissionObservabilityRead, func(_ http.ResponseWriter, r *http.Request, _ d.Operator) (int, any, error) {
			return http.StatusOK, obs.Health(r.Context()), nil
		}))
		mux.HandleFunc("GET /v1/admin/observability/snapshot", serveAdmin(d.PermissionObservabilityRead, func(_ http.ResponseWriter, r *http.Request, _ d.Operator) (int, any, error) {
			v, err := obs.Snapshot(r.Context())
			return http.StatusOK, v, err
		}))
		mux.HandleFunc("GET /v1/admin/observability/metrics", serveAdmin(d.PermissionObservabilityRead, func(_ http.ResponseWriter, r *http.Request, _ d.Operator) (int, any, error) {
			q := r.URL.Query()
			v, err := obs.Metrics(r.Context(), q.Get("group"), q.Get("window"))
			return http.StatusOK, v, err
		}))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		fail(w, d.ErrNotFound)
	})

	authenticatedAdmin := operatorBearer(mux, identities)
	outer.Handle("/v1/admin", authenticatedAdmin)
	outer.Handle("/v1/admin/", authenticatedAdmin)
	outer.Handle("/", next)
	return outer
}

func operatorBearer(mux *http.ServeMux, identities map[string]d.Operator) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		r, span := telemetry.Server(r, pattern)
		defer span.End()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Request-ID", d.NewID())
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		op, exists := identities[token]
		if !ok || !exists || op.ID == "" || len(r.Header.Values("Authorization")) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			fail(w, d.ErrUnauthorized)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(context.WithValue(ctx, operatorKey{}, op)))
	})
}

func serveAdmin(requiredPermission string, fn adminEndpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		op := r.Context().Value(operatorKey{}).(d.Operator)
		var (
			code int
			data any
			err  error
		)
		if requiredPermission != "" && !op.HasPermission(requiredPermission) {
			err = d.ErrForbidden
		} else {
			code, data, err = fn(w, r, op)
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
		workerID := r.PathValue("workerID")
		if workerID != "" {
			telemetry.Attr(r.Context(), "worker.id", workerID)
		}
		sc := trace.SpanContextFromContext(r.Context())
		slog.Info("runtime admin request",
			"trace_id", sc.TraceID().String(),
			"span_id", sc.SpanID().String(),
			"request_id", w.Header().Get("X-Request-ID"),
			"operator_id", op.ID,
			"resource_id", workerID,
			"route", r.Pattern,
			"status", code,
		)
	}
}

func adminLimit(r *http.Request) (int, error) {
	if !r.URL.Query().Has("limit") {
		return 20, nil
	}
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n < 1 || n > 100 {
		return 0, d.ErrInvalidRequest
	}
	return n, nil
}

func adminBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil || !utf8.Valid(raw) {
		return false
	}
	parsed, ok := jsonvalue.Parse(raw, false)
	if !ok {
		return false
	}
	if _, isObj := parsed.(map[string]any); !isObj {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil
}
