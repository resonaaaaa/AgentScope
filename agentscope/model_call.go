package agentscope

import (
	"context"
	"errors"
	"slices"
	"strings"
)

type ModelInvocationKey string
type ModelCallOptions struct{ InvocationKey ModelInvocationKey }
type ModelCallRef struct{ runID, callID string }

func (ref ModelCallRef) ID() string { return ref.callID }

type ModelExecutor interface {
	Call(context.Context, ModelRequest) (ModelResponse, error)
}
type ModelExecutorFunc func(context.Context, ModelRequest) (ModelResponse, error)

func (f ModelExecutorFunc) Call(ctx context.Context, req ModelRequest) (ModelResponse, error) {
	return f(ctx, req)
}

type modelRecord struct {
	request  ModelRequest
	response ModelResponse
	source   string
	state    operationState
}

func copyResponse(resp ModelResponse) ModelResponse {
	resp.Message.ToolCalls = slices.Clone(resp.Message.ToolCalls)
	for i, c := range resp.Message.ToolCalls {
		resp.Message.ToolCalls[i].Arguments = slices.Clone(c.Arguments)
	}
	if resp.Usage != nil {
		usage := *resp.Usage
		resp.Usage = &usage
	}
	return resp
}

func validResponse(resp ModelResponse) bool {
	seen := map[string]bool{}
	for _, c := range resp.Message.ToolCalls {
		if strings.TrimSpace(c.ID) == "" || seen[c.ID] || strings.TrimSpace(c.Name) == "" || !objectJSON(c.Arguments) {
			return false
		}
		seen[c.ID] = true
	}
	return true
}

func (r *Run) startModel(ctx context.Context, req ModelRequest, executor any, opts ModelCallOptions, stream bool) (*operation, ModelCallRef, error) {
	key := string(opts.InvocationKey)
	if (r.mode != ModeLive && key == "") || strings.TrimSpace(key) != key || (r.mode != ModeReplay && missing(executor)) {
		r.reject(CallModel, RejectInvalid)
		return nil, ModelCallRef{}, validationError("ModelCall", r.id, ErrInvalidConfig, nil)
	}
	start := callStart{Identity: identity{Kind: "model", Key: key}, Request: &req, Stream: stream}
	op, err := r.startCall(ctx, start, EventModelCallStarted, "")
	if err != nil {
		return nil, ModelCallRef{}, err
	}
	source := op.id
	if op.history != nil {
		source = op.history.id
	}
	r.mu.Lock()
	r.models[op.id] = &modelRecord{request: *op.start.Request, source: source, state: opRunning}
	r.mu.Unlock()
	return op, ModelCallRef{r.id, op.id}, nil
}

func (op *operation) finishModel(resp ModelResponse, err error, stage FailureStage) error {
	if err == nil && !validResponse(resp) {
		err = ErrModelProtocol
	}
	end := callEnd{Failure: recordFailure(err, stage)}
	if err == nil {
		end.Response = &resp
		// Preserve the exact bytes used for declaration checks across JSON round trips.
		for _, call := range resp.Message.ToolCalls {
			end.Arguments = append(end.Arguments, call.Arguments)
		}
	}
	// A local cancellation or early Close takes precedence over the recorded end.
	interrupted := op.ctx.Err() != nil || errors.Is(err, ErrModelStreamClosed)
	if op.history != nil && op.run.options.StrictReplay && !sameResult(end, *op.history.end) {
		r := op.run
		r.mu.Lock()
		err = errors.Join(err, r.noteMismatch(op.history.endSeq, "call.result"))
		r.mu.Unlock()
	} else if op.history != nil && !interrupted && !sameResult(end, *op.history.end) {
		err = ErrReplayMismatch
	}
	if err == nil {
		op.response = copyResponse(resp)
	}
	op.observeFailure(err, stage)
	if err == nil && op.observation != nil && resp.Usage != nil {
		u := *resp.Usage
		op.observation.summary.Usage = &u
	}
	return op.finish(encoded(EventModelCallFinished, end), err)
}

func (r *Run) ModelCall(ctx context.Context, req ModelRequest, executor ModelExecutor, opts ModelCallOptions) (ModelResponse, ModelCallRef, error) {
	op, ref, err := r.startModel(ctx, req, executor, opts, false)
	if err != nil {
		return ModelResponse{}, ModelCallRef{}, err
	}
	var resp ModelResponse
	if op.history != nil {
		end := op.history.end
		if end.Response != nil {
			resp = copyResponse(*end.Response)
		}
		err = end.Failure.restore()
	} else {
		resp, err = executor.Call(op.ctx, req)
		if err == nil {
			err = op.ctx.Err()
		}
	}
	err = op.finishModel(resp, err, FailureStageModelExecution)
	op.observation.end()
	if err != nil {
		return ModelResponse{}, ModelCallRef{}, err
	}
	return resp, ref, nil
}

type recordedFailure struct {
	Stage FailureStage
	Kind  ErrorKind
	Code  string
}

func (f *recordedFailure) Error() string        { return string(f.Stage) + ": " + f.Code }
func (f *recordedFailure) ErrorKind() ErrorKind { return f.Kind }
func (f *recordedFailure) ErrorCode() string    { return f.Code }
func (f *recordedFailure) restore() error {
	if f == nil {
		return nil
	}
	switch f.Code {
	case "canceled":
		return context.Canceled
	case "timeout":
		return context.DeadlineExceeded
	case "closed":
		return ErrModelStreamClosed
	case "protocol":
		return ErrModelProtocol
	case "recording":
		return ErrRecording
	}
	return f
}
func recordFailure(err error, stage FailureStage) *recordedFailure {
	if err == nil {
		return nil
	}
	f := &recordedFailure{Stage: stage, Kind: ErrorKindUnknown, Code: "execution"}
	var semantic SemanticError
	switch {
	case errors.Is(err, ErrRecording):
		f.Kind, f.Code = ErrorKindRecording, "recording"
	case errors.Is(err, ErrModelStreamClosed):
		f.Code = "closed"
	case errors.Is(err, ErrModelProtocol):
		f.Kind, f.Code = ErrorKindProtocol, "protocol"
	case errors.Is(err, context.Canceled):
		f.Kind, f.Code = ErrorKindCanceled, "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		f.Kind, f.Code = ErrorKindTimeout, "timeout"
	case errors.As(err, &semantic):
		if semantic.ErrorCode() != "" {
			f.Kind, f.Code = semantic.ErrorKind(), semantic.ErrorCode()
		}
	}
	return f
}
