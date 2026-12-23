// Package worker runs registered agents against the Runtime HTTP API.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

type AgentKey struct{ Type, Version, SchemaVersion string }

type AgentFactory interface {
	New(context.Context, json.RawMessage) (Agent, error)
}
type FactoryFunc func(context.Context, json.RawMessage) (Agent, error)

func (f FactoryFunc) New(ctx context.Context, config json.RawMessage) (Agent, error) {
	return f(ctx, config)
}

type Agent interface {
	Execute(context.Context, json.RawMessage, *Execution) (json.RawMessage, error)
}

// Execution deliberately keeps Run.Finish and Scope ownership inside the worker.
type Execution struct {
	run      *as.Run
	recovery *recovery
}

func (e *Execution) ModelCall(ctx context.Context, r as.ModelRequest, m as.ModelExecutor, o as.ModelCallOptions) (as.ModelResponse, as.ModelCallRef, error) {
	return e.run.ModelCall(ctx, r, m, o)
}

func (e *Execution) StreamModelCall(ctx context.Context, r as.ModelRequest, m as.StreamingModel, o as.ModelCallOptions) (*as.ModelCallStream, as.ModelCallRef, error) {
	return e.run.StreamModelCall(ctx, r, m, o)
}

func (e *Execution) ExecuteTool(ctx context.Context, ref as.ModelCallRef, c as.ToolCall, t as.ToolExecutor) (as.ToolExecutionResult, error) {
	return e.run.ExecuteTool(ctx, ref, c, t)
}

func (e *Execution) ExecuteToolDirect(ctx context.Context, key as.ToolInvocationKey, c as.ToolCallRequest, t as.ToolExecutor) (as.ToolExecutionResult, error) {
	return e.run.ExecuteToolDirect(ctx, key, c, t)
}

// Message is persisted and may be visible to the task owner. Cause stays local.
type AgentError struct {
	Code, Message string
	Retryable     bool
	Cause         error
}

func (e *AgentError) Error() string { return e.Code + ": " + e.Message }
func (e *AgentError) Unwrap() error { return e.Cause }

type Registry struct {
	mu         sync.RWMutex
	frozen     bool
	factories  map[AgentKey]AgentFactory
	migrations map[transition]Migration
}

func valid(v string, n int) bool {
	return len(v) > 0 && len(v) <= n && strings.TrimSpace(v) == v && utf8.ValidString(v)
}

func (r *Registry) Register(k AgentKey, f AgentFactory) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen || f == nil || !valid(k.Type, 128) || !valid(k.Version, 64) || !valid(k.SchemaVersion, 64) || r.factories[k] != nil {
		return errors.New("invalid, duplicate or frozen agent registration")
	}
	if r.factories == nil {
		r.factories = make(map[AgentKey]AgentFactory)
	}
	r.factories[k] = f
	return nil
}

func (r *Registry) Resolve(k AgentKey) (AgentFactory, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	f := r.factories[k]
	if f == nil {
		return nil, errors.New("unsupported agent")
	}
	return f, nil
}

func (r *Registry) List() []AgentKey {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]AgentKey, 0, len(r.factories))
	for k := range r.factories {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.SchemaVersion < b.SchemaVersion
	})
	return keys
}

func (r *Registry) freeze() []d.WorkerCapability {
	r.mu.Lock()
	r.frozen = true
	r.mu.Unlock()
	var caps []d.WorkerCapability
	for _, k := range r.List() {
		caps = append(caps, d.WorkerCapability{AgentType: k.Type, AgentVersion: k.Version, SchemaVersion: k.SchemaVersion})
	}
	return caps
}
