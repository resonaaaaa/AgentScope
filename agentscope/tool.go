package agentscope

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrToolNotFound indicates that a tool name is not registered.
var ErrToolNotFound = errors.New("tool not found")

// ToolDefinition describes a tool visible to the model.
type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// ToolExecutor executes a tool call.
type ToolExecutor interface {
	Execute(
		ctx context.Context,
		arguments json.RawMessage,
	) (json.RawMessage, error)
}

// RegisteredTool pairs a model-visible definition with its executor.
type RegisteredTool struct {
	Definition ToolDefinition
	Executor   ToolExecutor
}

// ToolRegistry stores tools by name.
type ToolRegistry struct {
	tools  map[string]RegisteredTool
	frozen bool
	order  []string
}

func (tr *ToolRegistry) snapshot() *ToolRegistry {
	if tr == nil {
		return nil
	}
	copy := &ToolRegistry{frozen: true, tools: make(map[string]RegisteredTool, len(tr.tools)), order: slices.Clone(tr.order)}
	for name, tool := range tr.tools {
		tool.Definition.Parameters = slices.Clone(tool.Definition.Parameters)
		copy.tools[name] = tool
	}
	return copy
}

// Register adds a tool after validating its name, schema JSON, and executor.
func (tr *ToolRegistry) Register(tool RegisteredTool) error {
	if tr.frozen {
		return ErrToolRegistryFrozen
	}
	name := tool.Definition.Name
	if strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name {
		return errors.New("invalid tool name")
	}
	if _, exists := tr.tools[name]; exists {
		return fmt.Errorf("tool %q is already registered", name)
	}
	if !json.Valid(tool.Definition.Parameters) {
		return fmt.Errorf("tool %q has invalid parameters JSON", name)
	}
	if tool.Executor == nil {
		return fmt.Errorf("tool %q has no executor", name)
	}
	if tr.tools == nil {
		tr.tools = make(map[string]RegisteredTool)
	}
	tool.Definition.Parameters = slices.Clone(tool.Definition.Parameters)
	tr.tools[name] = tool
	tr.order = append(tr.order, name)
	return nil
}

// Definitions returns copies in registration order for SDK snapshots and
// in the original name order for standalone registries.
func (tr *ToolRegistry) Definitions() []ToolDefinition {
	names := tr.order
	if !tr.frozen {
		names = slices.Clone(names)
		slices.Sort(names)
	}

	definitions := make([]ToolDefinition, 0, len(names))
	for _, name := range names {
		definition := tr.tools[name].Definition
		definition.Parameters = slices.Clone(definition.Parameters)
		definitions = append(definitions, definition)
	}
	return definitions
}

// Execute runs the tool registered under name.
func (tr *ToolRegistry) Execute(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error) {
	if !json.Valid(arguments) {
		return nil, fmt.Errorf("invalid arguments JSON: %q", arguments)
	}

	tool, ok := tr.tools[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrToolNotFound, name)
	}
	return tool.Executor.Execute(ctx, arguments)
}
