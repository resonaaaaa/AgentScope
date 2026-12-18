package agentscope

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
)

type ToolInvocationKey string
type ToolCallOrigin string

const (
	ToolCallOriginModel  ToolCallOrigin = "model"
	ToolCallOriginDirect ToolCallOrigin = "direct"
)

type ToolCallRequest struct {
	Name      string
	Arguments json.RawMessage
}
type ToolResult struct {
	Output json.RawMessage `json:",omitempty"`
	Error  *ToolError
}
type ToolError struct{ Code, Message string }
type ToolExecutionResult struct {
	CallID string
	Result ToolResult
}

type ToolExecutor interface {
	Execute(context.Context, ToolCallRequest) (ToolResult, error)
}
type ToolExecutorFunc func(context.Context, ToolCallRequest) (ToolResult, error)

func (f ToolExecutorFunc) Execute(ctx context.Context, c ToolCallRequest) (ToolResult, error) {
	return f(ctx, c)
}

type ToolRegistry struct {
	mu          sync.RWMutex
	frozen      bool
	definitions []ToolDefinition
	executors   map[string]ToolExecutor
}

func NewToolRegistry() *ToolRegistry { return &ToolRegistry{} }
func objectJSON(raw []byte) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && b[0] == '{' && json.Valid(b)
}

// ValidateToolArguments checks the JSON object contract used by tool calls.
func ValidateToolArguments(raw json.RawMessage) error {
	if !objectJSON(raw) {
		return ErrInvalidToolCall
	}
	return nil
}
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

func normalizeTool(v ToolResult, err error) (ToolResult, error) {
	if err != nil {
		return ToolResult{}, err
	}
	if v.Error != nil {
		if len(v.Output) != 0 || strings.TrimSpace(v.Error.Code) == "" || strings.TrimSpace(v.Error.Message) == "" {
			return ToolResult{}, ErrInvalidToolResult
		}
	} else if len(v.Output) == 0 {
		v.Output = json.RawMessage("null")
	} else if !json.Valid(v.Output) {
		return ToolResult{}, ErrInvalidToolResult
	}
	return copyToolResult(v), nil
}

func copyToolResult(v ToolResult) ToolResult {
	v.Output = slices.Clone(v.Output)
	if v.Error != nil {
		toolError := *v.Error
		v.Error = &toolError
	}
	return v
}

func matchesDeclaration(resp ModelResponse, id string, c ToolCallRequest) bool {
	for _, decl := range resp.Message.ToolCalls {
		if decl.ID == id {
			return decl.Name == c.Name && bytes.Equal(decl.Arguments, c.Arguments)
		}
	}
	return false
}

func (r *Run) ExecuteTool(ctx context.Context, ref ModelCallRef, call ToolCall, exec ToolExecutor) (ToolExecutionResult, error) {
	r.mu.Lock()
	record := r.models[ref.callID]
	if ref.runID != r.id || record == nil || record.state != opSucceeded {
		r.mu.Unlock()
		return ToolExecutionResult{}, ErrInvalidModelCallRef
	}
	source, resp := record.source, record.response
	r.mu.Unlock()
	request := ToolCallRequest{call.Name, slices.Clone(call.Arguments)}
	if !matchesDeclaration(resp, call.ID, request) {
		return ToolExecutionResult{}, ErrToolCallMismatch
	}
	return r.execute(ctx, identity{Kind: "tool", Origin: ToolCallOriginModel, SourceModelCallID: source, ToolCallID: call.ID}, request, exec)
}

func (r *Run) ExecuteToolDirect(ctx context.Context, key ToolInvocationKey, call ToolCallRequest, exec ToolExecutor) (ToolExecutionResult, error) {
	if strings.TrimSpace(string(key)) == "" || strings.TrimSpace(string(key)) != string(key) {
		return ToolExecutionResult{}, ErrInvalidToolCall
	}
	call.Arguments = slices.Clone(call.Arguments)
	return r.execute(ctx, identity{Kind: "tool", Origin: ToolCallOriginDirect, Key: string(key)}, call, exec)
}

func (r *Run) execute(ctx context.Context, id identity, call ToolCallRequest, exec ToolExecutor) (ToolExecutionResult, error) {
	if strings.TrimSpace(call.Name) == "" || !objectJSON(call.Arguments) || (r.mode != ModeReplay && missing(exec)) {
		return ToolExecutionResult{}, ErrInvalidToolCall
	}
	op, err := r.startCall(ctx, callStart{Identity: id, Name: call.Name, Arguments: call.Arguments}, EventToolCallStarted)
	if err != nil {
		return ToolExecutionResult{}, err
	}
	var result ToolResult
	if op.history != nil {
		if op.history.end.Result != nil {
			result = copyToolResult(*op.history.end.Result)
		}
		err = op.history.end.Failure.restore()
	} else {
		result, err = normalizeTool(exec.Execute(op.ctx, call))
	}
	end := callEnd{Identity: id, Failure: recordFailure(err, FailureStageToolExecution)}
	if err == nil {
		end.Result = &result
	}
	err = op.finish(encoded(EventToolCallFinished, end), err)
	if err != nil {
		return ToolExecutionResult{CallID: op.id}, err
	}
	return ToolExecutionResult{op.id, result}, err
}
