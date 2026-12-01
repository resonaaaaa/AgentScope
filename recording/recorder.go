package recording

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

const defaultFinalizeTimeout = 10 * time.Second

func finalizeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), defaultFinalizeTimeout)
}

// Recorder persists run metadata and ordered call events.
type Recorder interface {
	StartRun(context.Context, Run) error
	Append(context.Context, ExecutionEvent) error
	FinishRun(context.Context, string, *agentscope.Message, error) error
}

// RecordRun keeps the Run lifecycle outside the Agent implementation.
func RecordRun(ctx context.Context, recorder Recorder, run Run, execute func(context.Context) (agentscope.Message, error)) (agentscope.Message, error) {
	if ctx == nil || recorder == nil || execute == nil {
		return agentscope.Message{}, errors.New("record run requires context, recorder, and execution")
	}
	if err := recorder.StartRun(ctx, run); err != nil {
		return agentscope.Message{}, &WriteError{Stage: "run_started", Cause: err}
	}
	output, runErr := execute(ctx)
	var recordedOutput *agentscope.Message
	if runErr == nil {
		recordedOutput = &output
	}
	finishCtx, cancel := finalizeContext(ctx)
	defer cancel()
	if err := recorder.FinishRun(finishCtx, run.ID, recordedOutput, runErr); err != nil {
		return agentscope.Message{}, errors.Join(runErr, &WriteError{Stage: "run_finished", Cause: err})
	}
	if runErr != nil {
		return agentscope.Message{}, runErr
	}
	return output, nil
}

type pendingCall struct {
	kind     EventKind
	toolName string
}

func validateCallEvent(event ExecutionEvent, pending map[string]pendingCall) error {
	if event.CallID == "" {
		return errors.New("call ID is empty")
	}
	switch event.Kind {
	case EventModelCallStarted, EventToolCallStarted:
		if _, exists := pending[event.CallID]; exists {
			return fmt.Errorf("call %q already started", event.CallID)
		}
		pending[event.CallID] = pendingCall{kind: event.Kind, toolName: event.ToolName}
	case EventModelCallFinished:
		if pending[event.CallID].kind != EventModelCallStarted {
			return fmt.Errorf("model call %q has no matching start", event.CallID)
		}
		delete(pending, event.CallID)
	case EventToolCallFinished:
		if pending[event.CallID].kind != EventToolCallStarted || pending[event.CallID].toolName != event.ToolName {
			return fmt.Errorf("tool call %q has no matching start", event.CallID)
		}
		delete(pending, event.CallID)
	default:
		return fmt.Errorf("event kind %q is not a call boundary", event.Kind)
	}
	return nil
}
