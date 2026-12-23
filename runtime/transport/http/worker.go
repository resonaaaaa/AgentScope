package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/runtime/application"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

// WithWorkers routes worker requests through a separate credential map.
func WithWorkers(owner http.Handler, s *application.Scheduler, tokens map[string]string) http.Handler {
	w := http.NewServeMux()
	w.HandleFunc("GET /v1/worker", serve(func(_ http.ResponseWriter, r *http.Request, id string) (int, any, error) {
		v, err := s.Worker(r.Context(), id)
		return 200, v, err
	}))
	w.HandleFunc("POST /v1/worker/register", serve(func(out http.ResponseWriter, r *http.Request, id string) (int, any, error) {
		var reg d.Registration
		if !workerBody(out, r, &reg) {
			return 0, nil, d.ErrInvalidTaskInput
		}
		v, err := s.Register(r.Context(), id, reg)
		return 200, v, err
	}))
	for _, op := range []string{"heartbeat", "drain"} {
		w.HandleFunc("POST /v1/worker/"+op, serve(func(_ http.ResponseWriter, r *http.Request, id string) (int, any, error) {
			v, err := s.Touch(r.Context(), id, op == "drain")
			return 200, v, err
		}))
	}
	w.HandleFunc("POST /v1/worker/claims", serve(func(_ http.ResponseWriter, r *http.Request, id string) (int, any, error) {
		if len(r.Header.Values("Idempotency-Key")) != 1 {
			return 0, nil, d.ErrInvalidTaskInput
		}
		a, err := s.Claim(r.Context(), id, r.Header.Get("Idempotency-Key"))
		if a == nil {
			return 204, nil, err
		}
		return 200, a, err
	}))
	for _, action := range []d.Action{d.Start, d.Renew, d.Release} {
		w.HandleFunc("POST /v1/worker/attempts/{id}/"+string(action), serve(func(out http.ResponseWriter, r *http.Request, id string) (int, any, error) {
			var req struct {
				Token uint64 `json:"fencing_token"`
			}
			if !workerBody(out, r, &req) {
				return 0, nil, d.ErrInvalidTaskInput
			}
			l, err := s.Act(r.Context(), id, r.PathValue("id"), req.Token, action)
			if action == d.Release {
				return 204, nil, err
			}
			return 200, l, err
		}))
	}
	for _, action := range []d.Action{d.BindRun, d.Complete, d.Fail, d.ConfirmCancel} {
		w.HandleFunc("POST /v1/worker/attempts/{id}/"+string(action), serve(func(out http.ResponseWriter, r *http.Request, id string) (int, any, error) {
			var v d.Submission
			if !workerBody(out, r, &v) {
				return 0, nil, d.ErrInvalidTaskInput
			}
			return 204, nil, s.Submit(r.Context(), id, r.PathValue("id"), action, v)
		}))
	}
	for _, action := range []d.RecoveryAction{d.SaveCheckpoint, d.LoadCheckpoint, d.RecordEffect, d.LookupEffect} {
		w.HandleFunc("POST /v1/worker/attempts/{id}/"+string(action), serve(func(out http.ResponseWriter, r *http.Request, id string) (int, any, error) {
			var v d.RecoveryRequest
			if !workerBody(out, r, &v) {
				return 0, nil, d.ErrInvalidTaskInput
			}
			result, err := s.Recovery(r.Context(), id, r.PathValue("id"), action, v)
			return 200, result, err
		}))
	}
	mux := http.NewServeMux()
	workers := authenticated(w, tokens)
	mux.Handle("/v1/worker", workers)
	mux.Handle("/v1/worker/", workers)
	mux.Handle("/", owner)
	return mux
}

func workerBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	limit := int64(128 << 10)
	switch dst.(type) {
	case *d.Submission, *d.RecoveryRequest:
		limit += d.MaxResultBytes
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || !utf8.Valid(raw) {
		return false
	}
	if _, ok := jsonvalue.Parse(raw, false); !ok {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil
}
