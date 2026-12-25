package httpapi

import (
	"log/slog"
	"net/http"
	"strconv"

	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func registerExecutionRoutes(mux *http.ServeMux, exec *application.ExecutionService) {
	if exec == nil {
		return
	}
	mux.HandleFunc("GET /v1/tasks/{id}/execution", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		v, err := exec.GetExecution(r.Context(), owner, r.PathValue("id"))
		return http.StatusOK, v, err
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/attempts/{attemptID}/run", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		headOnly := false
		if raw := r.URL.Query().Get("head_only"); raw != "" {
			v, err := strconv.ParseBool(raw)
			if err != nil {
				return 0, nil, d.ErrInvalidRequest
			}
			headOnly = v
		}
		v, err := exec.GetAttemptRun(r.Context(), owner, r.PathValue("id"), r.PathValue("attemptID"), headOnly)
		return http.StatusOK, v, err
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/attempts/{attemptID}/run/events", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		lim, err := adminLimit(r)
		if err != nil {
			return 0, nil, err
		}
		throughSeq, err := parseOptionalUint64(r, "through_sequence")
		if err != nil {
			return 0, nil, err
		}
		afterSeq, err := parseOptionalUint64(r, "after")
		if err != nil {
			return 0, nil, err
		}
		v, err := exec.ListRunEvents(r.Context(), owner, r.PathValue("id"), r.PathValue("attemptID"), throughSeq, afterSeq, lim)
		return http.StatusOK, v, err
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/attempts/{attemptID}/run/calls", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		lim, err := adminLimit(r)
		if err != nil {
			return 0, nil, err
		}
		throughSeq, err := parseOptionalUint64(r, "through_sequence")
		if err != nil {
			return 0, nil, err
		}
		afterSeq, err := parseOptionalUint64(r, "after")
		if err != nil {
			return 0, nil, err
		}
		var startSeq *uint64
		if r.URL.Query().Has("start_sequence") {
			n, err := parseOptionalUint64(r, "start_sequence")
			if err != nil || n == 0 {
				return 0, nil, d.ErrInvalidRequest
			}
			startSeq = &n
		}
		v, err := exec.ListRunCalls(r.Context(), owner, r.PathValue("id"), r.PathValue("attemptID"), throughSeq, afterSeq, startSeq, lim)
		return http.StatusOK, v, err
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/checkpoints/{checkpointID}", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		v, err := exec.GetCheckpoint(r.Context(), owner, r.PathValue("id"), r.PathValue("checkpointID"))
		return http.StatusOK, v, err
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/effects", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		lim, err := adminLimit(r)
		if err != nil {
			return 0, nil, err
		}
		v, err := exec.ListEffects(r.Context(), owner, r.PathValue("id"), r.URL.Query().Get("cursor"), lim)
		return http.StatusOK, v, err
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/effects/accesses", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		lim, err := adminLimit(r)
		if err != nil {
			return 0, nil, err
		}
		q := r.URL.Query()
		v, err := exec.ListEffectAccesses(r.Context(), owner, r.PathValue("id"), "", q.Get("attempt_id"), q.Get("cursor"), lim)
		return http.StatusOK, v, err
	}))
	mux.HandleFunc("GET /v1/tasks/{id}/effects/{effectID}/accesses", serve(func(_ http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		lim, err := adminLimit(r)
		if err != nil {
			return 0, nil, err
		}
		q := r.URL.Query()
		v, err := exec.ListEffectAccesses(r.Context(), owner, r.PathValue("id"), r.PathValue("effectID"), q.Get("attempt_id"), q.Get("cursor"), lim)
		return http.StatusOK, v, err
	}))
	mux.HandleFunc("POST /v1/tasks/{id}/execution/preview", serve(func(w http.ResponseWriter, r *http.Request, owner string) (int, any, error) {
		var req d.PreviewRequest
		if !adminBody(w, r, &req) {
			return 0, nil, d.ErrInvalidRequest
		}
		taskID := r.PathValue("id")
		res, err := exec.Preview(r.Context(), owner, taskID, req)
		reqID := w.Header().Get("X-Request-ID")
		resultCode := "ok"
		if err != nil {
			_, kind := classify(err)
			resultCode = kind.Error()
		}
		slog.Info("execution preview",
			"request_id", reqID,
			"owner_id", owner,
			"task_id", taskID,
			"resource_type", req.ResourceType,
			"field", req.Field,
			"attempt_id", req.AttemptID,
			"checkpoint_id", req.CheckpointID,
			"effect_id", req.EffectID,
			"result", resultCode,
		)
		return http.StatusOK, res, err
	}))
}

func parseOptionalUint64(r *http.Request, key string) (uint64, error) {
	if !r.URL.Query().Has(key) {
		return 0, nil
	}
	vals := r.URL.Query()[key]
	if len(vals) != 1 || vals[0] == "" {
		return 0, d.ErrInvalidRequest
	}
	n, err := strconv.ParseUint(vals[0], 10, 64)
	if err != nil {
		return 0, d.ErrInvalidRequest
	}
	return n, nil
}
