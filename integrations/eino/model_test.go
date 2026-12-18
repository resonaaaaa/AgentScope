package eino

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

type fakeModel struct {
	generate func(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error)
	calls    *atomic.Int32
	tools    []*schema.ToolInfo
}

func (f *fakeModel) Generate(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	f.calls.Add(1)
	return f.generate(ctx, messages, opts...)
}
func (f *fakeModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("unexpected stream")
}
func (f *fakeModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	derived := *f
	derived.tools = tools
	return &derived, nil
}

func ptr[T any](v T) *T { return &v }
func newRun(t *testing.T, config as.ScopeConfig, source string) (*as.Scope, *as.Run) {
	t.Helper()
	scope, err := as.NewScope(config)
	must(t, err)
	run, err := scope.StartRun(t.Context(), as.RunOptions{ReplaySourceRunID: source})
	must(t, err)
	return scope, run
}
func finish(t *testing.T, scope *as.Scope, run *as.Run) {
	t.Helper()
	must(t, run.Finish(t.Context(), as.RunOutcome{Status: as.RunStatusSucceeded}))
	must(t, scope.Close())
}
func callContext(ctx context.Context, run *as.Run, key as.ModelInvocationKey) context.Context {
	return ContextWithModelInvocationKey(ContextWithRun(ctx, run), key)
}

func TestOptions(t *testing.T) {
	cfg := Config{Model: "default", Temperature: ptr(0.7), TopP: ptr(0.9), MaxTokens: ptr(100)}
	adapter, err := NewChatModel(nil, cfg)
	must(t, err)
	*cfg.Temperature = 1.8
	*cfg.TopP = 0.1
	*cfg.MaxTokens = 1
	name, p, err := resolveOptions(adapter.config, []model.Option{model.WithModel("override"), model.WithTemperature(0)})
	must(t, err)
	if name != "override" || *p.Temperature != 0 || *p.TopP != float64(float32(0.9)) || *p.MaxTokens != 100 {
		t.Fatal(name, p)
	}
	_, p, err = resolveOptions(Config{}, nil)
	must(t, err)
	if p.Temperature != nil || p.TopP != nil || p.MaxTokens != nil {
		t.Fatal(p)
	}
	for _, tc := range []struct {
		choice schema.ToolChoice
		want   as.ToolChoice
	}{{schema.ToolChoiceAllowed, as.ToolChoiceAuto}, {schema.ToolChoiceForced, as.ToolChoiceRequired}, {schema.ToolChoiceForbidden, as.ToolChoiceNone}} {
		p, err := resolveModelParameters(cfg, []model.Option{model.WithToolChoice(tc.choice)})
		must(t, err)
		if p.ToolChoice != tc.want {
			t.Fatal(p)
		}
	}
	for _, opt := range []model.Option{model.WithStop([]string{"x"}), model.WrapImplSpecificOptFn(func(*struct{}) {}), model.WithToolChoice("unknown"), model.WithToolChoice(schema.ToolChoiceAllowed, "f"), model.WithTools(nil), model.WithTemperature(-1), model.WithTopP(2), model.WithMaxTokens(0), model.Option{}} {
		_, err := resolveModelParameters(Config{}, []model.Option{model.WithModel("model"), opt})
		requireError(t, err, ErrUnsupportedOption)
	}
}

func TestModelBoundaries(t *testing.T) {
	providerErr := errors.New("provider error")
	calls := new(atomic.Int32)
	provider := &fakeModel{calls: calls, generate: func(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
		return nil, providerErr
	}}
	cfg := Config{Model: "model", InvocationKeyResolver: func(context.Context, []*schema.Message) (as.ModelInvocationKey, error) { return "resolved", nil }}
	adapter, err := NewChatModel(provider, cfg)
	must(t, err)
	_, err = adapter.Generate(t.Context(), nil)
	requireError(t, err, ErrMissingRun)
	scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeLive}, "")
	noResolver, err := NewChatModel(provider, Config{})
	must(t, err)
	_, err = noResolver.Generate(ContextWithRun(t.Context(), run), nil)
	requireError(t, err, ErrMissingInvocationKey)
	ctx := callContext(t.Context(), run, "explicit")
	_, err = adapter.Generate(ctx, []*schema.Message{{Role: "other"}})
	requireError(t, err, ErrUnsupportedMessage)
	_, err = adapter.Generate(ctx, nil, model.WithStop([]string{"stop"}))
	requireError(t, err, ErrUnsupportedOption)
	_, err = adapter.Generate(ctx, nil, model.WithToolChoice(schema.ToolChoiceForced))
	requireError(t, err, ErrUnsupportedOption)
	_, err = adapter.Generate(ctx, nil)
	requireError(t, err, providerErr)
	_, err = adapter.Generate(ctx, nil)
	requireError(t, err, as.ErrModelInvocationAlreadyUsed)
	_, err = adapter.Generate(ContextWithRun(t.Context(), run), nil)
	requireError(t, err, providerErr)
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	nilAdapter, err := NewChatModel(nil, Config{})
	must(t, err)
	_, err = nilAdapter.Generate(callContext(t.Context(), run, "nil"), nil)
	requireError(t, err, ErrMissingModel)
	provider.generate = func(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) { return nil, nil }
	_, err = adapter.Generate(callContext(t.Context(), run, "nil-response"), nil)
	requireError(t, err, ErrUnsupportedMessage)
	_, err = adapter.Stream(ctx, nil)
	requireError(t, err, as.ErrModelInvocationAlreadyUsed)
	finish(t, scope, run)
}

func TestWithTools(t *testing.T) {
	provider := &fakeModel{calls: new(atomic.Int32)}
	base, err := NewChatModel(provider, Config{Model: "model"})
	must(t, err)
	tools := []*schema.ToolInfo{{Name: "a", ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{"x": {Type: schema.String}})}}
	a, err := base.WithTools(tools)
	must(t, err)
	b, err := base.WithTools([]*schema.ToolInfo{{Name: "b"}})
	must(t, err)
	tools[0].Name = "mutated"
	first, second := a.(*ChatModel), b.(*ChatModel)
	if len(base.tools) != 0 || first.tools[0].Name != "a" || second.tools[0].Name != "b" || first.underlying.(*fakeModel).tools[0].Name != "a" {
		t.Fatal("binding leaked")
	}
	first.underlying.(*fakeModel).tools[0].Name = "changed"
	if first.tools[0].Name != "a" {
		t.Fatal("provider mutated recorded definition")
	}
}
