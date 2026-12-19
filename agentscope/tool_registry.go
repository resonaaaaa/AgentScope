package agentscope

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
)

type ToolRegistry struct {
	mu          sync.RWMutex
	frozen      bool
	definitions []ToolDefinition
	executors   map[string]ToolExecutor
}

func NewToolRegistry() *ToolRegistry { return &ToolRegistry{} }

func (tr *ToolRegistry) Register(d ToolDefinition, e ToolExecutor) error {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.frozen {
		return ErrToolRegistryFrozen
	}
	if d.Name == "" || strings.TrimSpace(d.Name) != d.Name || !objectJSON(d.Parameters) || missing(e) {
		return ErrInvalidToolDefinition
	}
	if tr.executors == nil {
		tr.executors = make(map[string]ToolExecutor)
	}
	if _, ok := tr.executors[d.Name]; ok {
		return ErrToolAlreadyRegistered
	}
	d.Parameters = slices.Clone(d.Parameters)
	tr.definitions = append(tr.definitions, d)
	tr.executors[d.Name] = e
	return nil
}

func (tr *ToolRegistry) snapshot() *ToolRegistry {
	if tr == nil {
		return nil
	}
	tr.mu.RLock()
	defer tr.mu.RUnlock()
	snapshot := NewToolRegistry()
	for _, d := range tr.definitions {
		snapshot.Register(d, tr.executors[d.Name])
	}
	snapshot.frozen = true
	return snapshot
}

func (tr *ToolRegistry) Definitions() []ToolDefinition {
	tr.mu.RLock()
	defer tr.mu.RUnlock()
	defs := slices.Clone(tr.definitions)
	for i, d := range defs {
		defs[i].Parameters = slices.Clone(d.Parameters)
	}
	return defs
}

func (tr *ToolRegistry) Execute(ctx context.Context, c ToolCallRequest) (ToolResult, error) {
	c.Arguments = slices.Clone(c.Arguments)
	if ctx == nil || !objectJSON(c.Arguments) {
		return ToolResult{}, ErrInvalidToolCall
	}
	tr.mu.RLock()
	exec := tr.executors[c.Name]
	tr.mu.RUnlock()
	if exec == nil {
		return ToolResult{}, fmt.Errorf("%w: %s", ErrToolNotFound, c.Name)
	}
	return normalizeTool(exec.Execute(ctx, c))
}
