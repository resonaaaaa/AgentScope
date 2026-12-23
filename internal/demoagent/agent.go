package demoagent

import (
	"context"

	"errors"
	"fmt"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

const defaultMaxModelCall = 10

// Agent errors are stable values that callers can inspect with errors.Is.
var (
	ErrNoModel                 = errors.New("agent has no model")
	ErrNilContext              = errors.New("agent context is nil")
	ErrInvalidMaxModelCall     = errors.New("max loop count cannot be negative")
	ErrInvalidTimeout          = errors.New("timeout cannot be negative")
	ErrModelGeneration         = errors.New("generate model response")
	ErrInvalidModelRole        = errors.New("model returned a non-assistant message")
	ErrPendingToolCalls        = errors.New("model stopped with pending tool calls")
	ErrMaxModelCall            = errors.New("agent reached max loop count")
	ErrMissingToolCalls        = errors.New("model requested tools without tool calls")
	ErrMultipleToolCalls       = errors.New("model requested multiple tool calls; only one is supported")
	ErrNoToolRegistry          = errors.New("agent has no tool registry")
	ErrToolExecution           = errors.New("execute tool")
	ErrModelMaxLength          = errors.New("model stopped because it reached max length")
	ErrUnsupportedFinishReason = errors.New("unsupported finish reason")
)

// Agent runs a model and its registered tools.
type Agent struct {
	run      *agentscope.Run
	model    agentscope.ModelExecutor
	registry *agentscope.ToolRegistry
	config   AgentConfig
}

// AgentConfig controls one agent run.
type AgentConfig struct {
	MaxModelCall int
	Timeout      time.Duration
	ModelName    string
	Parameters   agentscope.ModelParameters
	SystemPrompt string
}

func NewAgent(run *agentscope.Run, model agentscope.ModelExecutor, registry *agentscope.ToolRegistry, config AgentConfig) *Agent {
	return &Agent{run: run,
		model:    model,
		registry: registry,
		config:   config,
	}
}

// Run sends input to the model and executes tool calls until it returns an answer.
func (a *Agent) Run(ctx context.Context, input string) (agentscope.Message, error) {
	if a == nil || a.run == nil || (a.model == nil && a.run.Mode() != agentscope.ModeReplay) {
		return agentscope.Message{}, ErrNoModel
	}
	if ctx == nil {
		return agentscope.Message{}, ErrNilContext
	}
	if a.config.MaxModelCall < 0 {
		return agentscope.Message{}, ErrInvalidMaxModelCall
	}
	if a.config.Timeout < 0 {
		return agentscope.Message{}, ErrInvalidTimeout
	}

	if a.config.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.config.Timeout)
		defer cancel()
	}

	maxModelCall := a.config.MaxModelCall
	if maxModelCall == 0 {
		maxModelCall = defaultMaxModelCall
	}

	messages := make([]agentscope.Message, 0, 2)
	if a.config.SystemPrompt != "" {
		messages = append(messages, agentscope.Message{Role: agentscope.RoleSystem, Content: a.config.SystemPrompt})
	}
	messages = append(messages, agentscope.Message{Role: agentscope.RoleUser, Content: input})

	for callCnt := 0; callCnt < maxModelCall; callCnt++ {
		if err := ctx.Err(); err != nil {
			return agentscope.Message{}, err
		}

		var definitions []agentscope.ToolDefinition
		if a.registry != nil {
			definitions = a.registry.Definitions()
		}
		response, ref, err := a.run.ModelCall(ctx, agentscope.ModelRequest{
			Model:      a.config.ModelName,
			Messages:   messages,
			Tools:      definitions,
			Parameters: a.config.Parameters,
		}, a.model, agentscope.ModelCallOptions{InvocationKey: agentscope.ModelInvocationKey(fmt.Sprintf("main/round-%d", callCnt))})
		if err != nil {
			return agentscope.Message{}, fmt.Errorf("%w: %w", ErrModelGeneration, err)
		}
		if err := ctx.Err(); err != nil {
			return agentscope.Message{}, err
		}
		if response.Message.Role != agentscope.RoleAssistant {
			return agentscope.Message{}, fmt.Errorf("%w: got %q", ErrInvalidModelRole, response.Message.Role)
		}
		messages = append(messages, response.Message)

		switch response.FinishReason {
		case agentscope.FinishReasonStop:
			if len(response.Message.ToolCalls) != 0 {
				return agentscope.Message{}, ErrPendingToolCalls
			}
			return response.Message, nil
		case agentscope.FinishReasonToolCall:
			if len(response.Message.ToolCalls) == 0 {
				return agentscope.Message{}, ErrMissingToolCalls
			}
			// We only support one tool call per model response. If the model wants to call multiple tools, it should do so in multiple responses.
			if len(response.Message.ToolCalls) > 1 {
				return agentscope.Message{}, ErrMultipleToolCalls
			}
			// If the model requested a tool call but the agent has reached the max loop count, the next iteration would be the last one, so we return an error instead of executing the tool call.
			// This prevents the agent from executing a tool call and then returning an answer that may not be valid because the model was not able to generate a response after the tool call.
			if callCnt == maxModelCall-1 {
				return agentscope.Message{}, fmt.Errorf("%w (%d): model requested tool calls", ErrMaxModelCall, maxModelCall)
			}

			if a.registry == nil {
				return agentscope.Message{}, ErrNoToolRegistry
			}
			for _, call := range response.Message.ToolCalls {
				if err := ctx.Err(); err != nil {
					return agentscope.Message{}, err
				}

				result, err := a.run.ExecuteTool(ctx, ref, call, a.registry)
				if err != nil {
					return agentscope.Message{}, fmt.Errorf("%w %q: %w", ErrToolExecution, call.Name, err)
				}

				if failure := result.Result.Error; failure != nil {
					return agentscope.Message{}, fmt.Errorf("%w: %s: %s", ErrToolExecution, failure.Code, failure.Message)
				}
				messages = append(messages, agentscope.Message{
					Role:       agentscope.RoleTool,
					ToolCallID: call.ID,
					Content:    string(result.Result.Output),
				})
			}
		case agentscope.FinishReasonLength:
			return agentscope.Message{}, ErrModelMaxLength
		default:
			return agentscope.Message{}, fmt.Errorf("%w %q", ErrUnsupportedFinishReason, response.FinishReason)
		}
	}

	return agentscope.Message{}, fmt.Errorf("%w (%d)", ErrMaxModelCall, maxModelCall)
}
