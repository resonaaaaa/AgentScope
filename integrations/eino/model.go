package eino

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type ChatModel struct {
	underlying model.BaseChatModel
	config     Config
	tools      []as.ToolDefinition
}

var _ model.BaseChatModel = (*ChatModel)(nil)
var _ model.ToolCallingChatModel = (*ChatModel)(nil)

func nilComponent(m any) bool {
	if m == nil {
		return true
	}
	v := reflect.ValueOf(m)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Func, reflect.Slice, reflect.Chan:
		return v.IsNil()
	}
	return false
}

// NewChatModel permits a nil underlying model for offline Replay.
func NewChatModel(underlying model.BaseChatModel, cfg Config) (*ChatModel, error) {
	if err := validateParameters(as.ModelParameters{Temperature: cfg.Temperature, TopP: cfg.TopP, MaxTokens: cfg.MaxTokens}); err != nil {
		return nil, err
	}
	if _, _, err := resolveOptions(cfg, nil); err != nil {
		return nil, err
	}
	if nilComponent(underlying) {
		underlying = nil
	}
	return &ChatModel{underlying: underlying, config: cfg.clone()}, nil
}

type preparedCall struct {
	run      *as.Run
	request  as.ModelRequest
	options  as.ModelCallOptions
	executor *modelExecutor
}

func (m *ChatModel) prepare(ctx context.Context, messages []*schema.Message, opts []model.Option) (*preparedCall, error) {
	run, ok := RunFromContext(ctx)
	if !ok {
		return nil, ErrMissingRun
	}
	key, ok := ModelInvocationKeyFromContext(ctx)
	if !ok && m.config.InvocationKeyResolver != nil {
		var err error
		key, err = m.config.InvocationKeyResolver(ctx, messages)
		if err != nil {
			return nil, err
		}
	}
	if string(key) == "" || strings.TrimSpace(string(key)) != string(key) {
		return nil, ErrMissingInvocationKey
	}
	converted, err := ToAgentScopeMessages(messages)
	if err != nil {
		return nil, err
	}
	name, params, err := resolveOptions(m.config, opts)
	if err != nil {
		return nil, err
	}
	if run.Mode() != as.ModeLive && name == "" {
		return nil, fmt.Errorf("%w: model name required for Record and Replay", ErrUnsupportedOption)
	}
	if params.ToolChoice == as.ToolChoiceRequired && len(m.tools) == 0 {
		return nil, fmt.Errorf("%w: required tool choice without tools", ErrUnsupportedOption)
	}
	req := as.ModelRequest{Model: name, Messages: converted, Parameters: params, Tools: cloneDefinitions(m.tools)}
	call := &preparedCall{run: run, request: req, options: as.ModelCallOptions{InvocationKey: key}}
	if run.Mode() != as.ModeReplay {
		if m.underlying == nil {
			return nil, ErrMissingModel
		}
		call.executor = &modelExecutor{underlying: m.underlying}
	}
	return call, nil
}

func (m *ChatModel) Generate(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	call, err := m.prepare(ctx, messages, opts)
	if err != nil {
		return nil, err
	}
	resp, ref, err := call.run.ModelCall(ctx, call.request, call.executor, call.options)
	if err != nil {
		return nil, err
	}
	msg, err := ToEinoResponse(resp)
	if err != nil {
		return nil, err
	}
	msg.Extra = map[string]any{modelOriginKey: ref}
	return msg, nil
}

func cloneDefinitions(definitions []as.ToolDefinition) []as.ToolDefinition {
	result := slices.Clone(definitions)
	for i := range result {
		result[i].Parameters = slices.Clone(result[i].Parameters)
	}
	return result
}

func (m *ChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	definitions, err := ToAgentScopeToolDefinitions(tools)
	if err != nil {
		return nil, err
	}
	derived := &ChatModel{underlying: m.underlying, config: m.config.clone(), tools: definitions}
	if m.underlying == nil {
		return derived, nil
	}
	binder, ok := m.underlying.(model.ToolCallingChatModel)
	if !ok {
		return nil, fmt.Errorf("%w: underlying model does not support WithTools", ErrUnsupportedOption)
	}
	copied := make([]*schema.ToolInfo, len(definitions))
	for i, definition := range definitions {
		copied[i], err = ToEinoToolInfo(definition)
		if err != nil {
			return nil, err
		}
	}
	derived.underlying, err = binder.WithTools(copied)
	if err != nil {
		return nil, err
	}
	if nilComponent(derived.underlying) {
		return nil, ErrMissingModel
	}
	return derived, nil
}
