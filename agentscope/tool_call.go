package agentscope

import (
	"bytes"
	"context"
	"slices"
	"strings"
)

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
		r.reject(CallTool, RejectInvalid)
		return ToolExecutionResult{}, ErrInvalidModelCallRef
	}
	source, resp := record.source, record.response
	r.mu.Unlock()
	request := ToolCallRequest{call.Name, slices.Clone(call.Arguments)}
	if !matchesDeclaration(resp, call.ID, request) {
		if r.options.StrictReplay {
			r.mu.Lock()
			r.diverge("tool.declaration")
			r.mu.Unlock()
		}
		r.reject(CallTool, RejectInvalid)
		return ToolExecutionResult{}, ErrToolCallMismatch
	}
	return r.execute(ctx, identity{Kind: "tool", Origin: ToolCallOriginModel, SourceModelCallID: source, ToolCallID: call.ID}, request, exec, ref.ID())
}

func (r *Run) ExecuteToolDirect(ctx context.Context, key ToolInvocationKey, call ToolCallRequest, exec ToolExecutor) (ToolExecutionResult, error) {
	if strings.TrimSpace(string(key)) == "" || strings.TrimSpace(string(key)) != string(key) {
		r.reject(CallTool, RejectInvalid)
		return ToolExecutionResult{}, ErrInvalidToolCall
	}
	call.Arguments = slices.Clone(call.Arguments)
	return r.execute(ctx, identity{Kind: "tool", Origin: ToolCallOriginDirect, Key: string(key)}, call, exec, "")
}

func (r *Run) execute(ctx context.Context, id identity, call ToolCallRequest, exec ToolExecutor, source string) (ToolExecutionResult, error) {
	if strings.TrimSpace(call.Name) == "" || !objectJSON(call.Arguments) || (r.mode != ModeReplay && missing(exec)) {
		r.reject(CallTool, RejectInvalid)
		return ToolExecutionResult{}, ErrInvalidToolCall
	}
	op, err := r.startCall(ctx, callStart{Identity: id, Name: call.Name, Arguments: call.Arguments}, EventToolCallStarted, source)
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
	op.observeFailure(err, FailureStageToolExecution)
	if err == nil && result.Error != nil && op.observation != nil {
		op.observation.summary.Outcome = CallBusinessError
	}
	err = op.finish(encoded(EventToolCallFinished, end), err)
	op.observation.end()
	if err != nil {
		return ToolExecutionResult{CallID: op.id}, err
	}
	return ToolExecutionResult{op.id, result}, err
}
