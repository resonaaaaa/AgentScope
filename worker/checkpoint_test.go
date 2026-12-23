package worker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestCheckpointCompatibility(t *testing.T) {
	from := AgentKey{"job", "1", "old"}
	to := AgentKey{"job", "1", "new"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cp := &d.CheckpointSnapshot{State: []byte("42")}
		cp.ID = "source"
		cp.AgentType, cp.AgentVersion, cp.SchemaVersion = from.Type, from.Version, from.SchemaVersion
		json.NewEncoder(w).Encode(d.RecoveryResponse{Checkpoint: cp})
	}))
	defer srv.Close()
	var reg Registry
	err := reg.Register(to, FactoryFunc(func(context.Context, json.RawMessage) (Agent, error) {
		return agentFunc(func(ctx context.Context, input json.RawMessage, e *Execution) (json.RawMessage, error) {
			cp := e.Checkpoint().Resume()
			if cp == nil || cp.ID != "source" || string(cp.State) != `{"step":42}` {
				return nil, errors.New("missing migration")
			}
			cp.State[0] = 'x'
			return e.Checkpoint().Resume().State, nil
		}), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	w := worker{base: srv.URL + "/", registry: &reg, client: srv.Client()}
	c := &recovery{worker: w, source: "source", target: to, token: 1}
	def := d.Definition{AgentType: to.Type, AgentVersion: to.Version, SchemaVersion: to.SchemaVersion}
	r := w.invoke(t.Context(), def, &Execution{recovery: c})
	if r.err == nil || classify(r.err).Code != "checkpoint_incompatible" {
		t.Fatal(r.err)
	}
	migrate := func(_ context.Context, raw json.RawMessage) (json.RawMessage, error) {
		if string(raw) != "42" {
			return nil, errors.New("wrong state")
		}
		return []byte(`{"step":42}`), nil
	}
	if reg.RegisterMigration(from, to, migrate) != nil || reg.RegisterMigration(from, to, migrate) == nil {
		t.Fatal("migration registration")
	}
	reg.freeze()
	r = w.invoke(t.Context(), def, &Execution{recovery: c})
	if r.err != nil || string(r.output) != `{"step":42}` {
		t.Fatal(r)
	}
	c.target.Version = "2"
	if _, err = c.Latest(t.Context()); err == nil || classify(err).Code != "checkpoint_incompatible" {
		t.Fatal("silent version conversion")
	}
}

func TestCheckpointRequestRetry(t *testing.T) {
	var calls atomic.Int32
	ids := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v d.RecoveryRequest
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil || v.FencingToken != 7 {
			t.Error(v, err)
		}
		ids <- v.RequestID
		if calls.Add(1) == 1 {
			panic(http.ErrAbortHandler)
		}
		cp := new(d.CheckpointSnapshot)
		cp.ID = "committed"
		json.NewEncoder(w).Encode(d.RecoveryResponse{Checkpoint: cp})
	}))
	defer srv.Close()
	c := &recovery{worker: worker{base: srv.URL + "/", client: srv.Client()}, token: 7}
	cp, err := c.Save(t.Context(), []byte("42"))
	if err != nil || cp.ID != "committed" || calls.Load() != 2 {
		t.Fatal(cp, err)
	}
	if first := <-ids; first == "" || first != <-ids {
		t.Fatal("changed request ID")
	}
	for _, invalid := range []json.RawMessage{nil, []byte("null"), []byte(`{"x":1,"x":2}`), make([]byte, d.MaxResultBytes+1)} {
		if _, err = c.Save(t.Context(), invalid); !errors.Is(err, d.ErrInvalidTaskInput) {
			t.Fatal("invalid checkpoint", err)
		}
	}
}
