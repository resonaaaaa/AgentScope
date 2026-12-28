package worker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
	"github.com/resonaaaaa/AgentScope/storage/memory"
)

type agentFunc func(context.Context, json.RawMessage, *Execution) (json.RawMessage, error)

func (f agentFunc) Execute(c context.Context, b json.RawMessage, e *Execution) (json.RawMessage, error) {
	return f(c, b, e)
}

func TestRegistry(t *testing.T) {
	var r Registry
	k := AgentKey{"test", "v1", "a"}
	f := FactoryFunc(func(context.Context, json.RawMessage) (Agent, error) { return nil, nil })
	if r.Register(k, f) != nil || r.Register(k, f) == nil {
		t.Fatal("duplicate")
	}
	for _, wrong := range []AgentKey{{"test", "v2", "a"}, {"test", "v1", "b"}} {
		if _, err := r.Resolve(wrong); err == nil {
			t.Fatal(wrong)
		}
	}
	if caps := r.freeze(); len(caps) != 1 || caps[0].AgentVersion != "v1" || r.Register(AgentKey{"new", "1", "1"}, f) == nil {
		t.Fatal(caps)
	}
}

func TestExecution(t *testing.T) {
	for _, tc := range []struct{ name, end, code string }{
		{"drain", "complete", ""}, {"shutdown", "release", ""}, {"timeout", "fail", "attempt_timeout"}, {"deadline", "", ""}, {"lease", "", ""}, {"cancel", "cancel", ""}, {"failure", "fail", "invalid_input"}, {"panic", "fail", "agent_panic"}, {"bad_result", "fail", "invalid_result"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parent, stop := context.WithTimeout(t.Context(), 15*time.Second)
			defer stop()
			ctx, shutdown := context.WithCancel(parent)
			defer shutdown()
			entered := make(chan struct{})
			drained := make(chan struct{})
			cancelled := make(chan struct{})
			var allocated atomic.Bool
			var posted atomic.Pointer[d.Submission]
			var action atomic.Value
			action.Store("")
			def := d.Definition{AgentType: "test", AgentVersion: "1", SchemaVersion: "1", Config: []byte(`{"x":2}`), Input: []byte("42"), Policy: d.ExecutionPolicy{TimeoutSeconds: 6}}
			if tc.name == "timeout" {
				def.Policy.TimeoutSeconds = 2
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				op := path.Base(r.URL.Path)
				switch op {
				case "register":
					var reg d.Registration
					if json.NewDecoder(r.Body).Decode(&reg) != nil || len(reg.Capabilities) != 1 || reg.Capabilities[0].AgentType != "test" {
						t.Error("capabilities")
					}
				case "claims":
					if allocated.CompareAndSwap(false, true) {
						assigned := def
						if tc.name == "deadline" {
							dl := time.Now().Add(1500 * time.Millisecond)
							assigned.Policy.Deadline = &dl
						}
						json.NewEncoder(w).Encode(d.Assignment{Task: d.Task{Definition: assigned}, Lease: d.Lease{TaskID: "task", WorkerID: "worker", AttemptID: "a", FencingToken: 1}})
						return
					}
				case "run", "start":
				case "renew":
					if tc.name == "lease" || tc.name == "cancel" {
						w.WriteHeader(409)
						reason := d.ErrLeaseLost
						if tc.name == "cancel" {
							reason = d.ErrTaskStateConflict
						}
						json.NewEncoder(w).Encode(map[string]string{"error": reason.Error()})
						return
					}
				case "drain":
					close(drained)
				default:
					var v d.Submission
					if json.NewDecoder(r.Body).Decode(&v) != nil {
						t.Error("body")
					}
					posted.Store(&v)
					action.Store(op)
					shutdown()
				}
				w.WriteHeader(204)
			}))
			defer srv.Close()
			var reg Registry
			err := reg.Register(AgentKey{"test", "1", "1"}, FactoryFunc(func(_ context.Context, c json.RawMessage) (Agent, error) {
				if string(c) != `{"x":2}` {
					t.Error("config")
				}
				return agentFunc(func(ctx context.Context, input json.RawMessage, e *Execution) (json.RawMessage, error) {
					if string(input) != "42" || e.run.ID() == "" {
						t.Error("execution context")
					}
					close(entered)
					switch tc.name {
					case "drain":
						<-drained
						return input, nil
					case "failure":
						return nil, &AgentError{Code: "invalid_input", Message: "bad input", Cause: errors.New("private")}
					case "panic":
						panic("private")
					case "bad_result":
						return []byte("not json"), nil
					}
					<-ctx.Done()
					close(cancelled)
					return nil, ctx.Err()
				}), nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			grace := 2 * time.Second
			if tc.name == "shutdown" {
				grace = 200 * time.Millisecond
			}
			done := make(chan error, 1)
			go func() {
				done <- Run(ctx, Config{RuntimeURL: srv.URL, Token: "token", Concurrency: 1, ShutdownGrace: grace, Registry: &reg, Recorder: memory.New()})
			}()
			select {
			case <-entered:
			case err := <-done:
				t.Fatalf("worker exited before execution started: err=%v action=%v", err, action.Load())
			case <-parent.Done():
				t.Fatal("not started")
			}
			if tc.name == "drain" || tc.name == "shutdown" {
				shutdown()
			}
			if tc.end == "" {
				select {
				case <-cancelled:
					shutdown()
				case <-parent.Done():
					t.Fatal("not cancelled")
				}
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-parent.Done():
				t.Fatal("shutdown timeout")
			}
			if action.Load() != tc.end {
				t.Fatal("action", action.Load())
			}
			select {
			case <-drained:
			default:
				t.Fatal("not drained")
			}
			if tc.code != "" {
				v := posted.Load()
				if v == nil || v.Failure == nil || v.Failure.Code != tc.code || strings.Contains(v.Failure.Message, "private") || v.Failure.Retryable != (tc.name == "timeout") {
					t.Fatal(v)
				}
			}
		})
	}
}
