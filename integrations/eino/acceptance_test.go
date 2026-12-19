package eino

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

// Three requests deliberately share every invocation key and tool ID.
type scenario struct {
	messages []*schema.Message
	index    int
	run      *as.Run
	reverse  [2]bool
}
type scenarioKey struct{}

func (s *scenario) args(round int) string {
	return fmt.Sprintf(`{ "case": %d, "round": %d }`, s.index, round)
}
func (s *scenario) native(round int) string {
	return []string{"", "plain text", `{"status":"ok"}`, s.args(round), "null", "\"quoted\""}[s.index+3*round]
}
func (s *scenario) registry(round int) string {
	if round == 1 {
		return fmt.Sprintf(`{"error":{"code":"denied","message":"case %d"}}`, s.index)
	}
	return []string{`{"ok":true}`, `[1,2]`, `"hello"`}[s.index]
}

type acceptanceProvider struct{ calls atomic.Int32 }

func (p *acceptanceProvider) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return p, nil
}
func (p *acceptanceProvider) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	p.calls.Add(1)
	s := ctx.Value(scenarioKey{}).(*scenario)
	run, _ := RunFromContext(ctx)
	o := model.GetCommonOptions(nil, opts...)
	if run != s.run || run.Mode() == as.ModeReplay || o.MaxTokens == nil || *o.MaxTokens != 100+s.index || len(o.Tools) != 2 {
		return nil, errors.New("unexpected provider call or leaked options")
	}
	round := len(in) / 3
	for r := 0; r < round; r++ {
		pair := in[2+3*r : 4+3*r]
		if pair[0].ToolCallID != "a" || pair[0].Content != s.native(r) || pair[1].ToolCallID != "b" || pair[1].Content != s.registry(r) {
			return nil, fmt.Errorf("wrong tool replies in round %d", r)
		}
	}
	if round == 2 {
		return schema.AssistantMessage(fmt.Sprintf("case %d done", s.index), nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{delta(0, "a", "native", s.args(round)), delta(1, "b", "registry", s.args(round))}), nil
}
func (p *acceptanceProvider) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := p.Generate(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg, {ResponseMeta: &schema.ResponseMeta{FinishReason: "tool_calls", Usage: &schema.TokenUsage{TotalTokens: 7}}}}), nil
}

func acceptanceGraph(t *testing.T, p *acceptanceProvider, node *ToolsNode) compose.Runnable[*scenario, *scenario] {
	base, err := NewChatModel(p, Config{Model: "acceptance"})
	must(t, err)
	infos, err := node.ToolInfos()
	must(t, err)
	bound, err := base.WithTools(infos)
	must(t, err)
	g := compose.NewGraph[*scenario, *scenario]()
	prev := compose.START
	for round := range 3 {
		name := fmt.Sprintf("model-%d", round)
		plan := func(ctx context.Context, s *scenario) (*scenario, error) {
			ctx = ContextWithModelInvocationKey(ctx, as.ModelInvocationKey(name))
			opts := []model.Option{model.WithMaxTokens(100 + s.index)}
			var msg *schema.Message
			var err error
			if round == 1 {
				reader, e := bound.Stream(ctx, s.messages, opts...)
				if e != nil {
					return nil, e
				}
				msg, err = schema.ConcatMessageStream(reader)
			} else {
				msg, err = bound.Generate(ctx, s.messages, opts...)
			}
			if err != nil {
				return nil, err
			}
			if round == 1 && (msg.ResponseMeta == nil || msg.ResponseMeta.FinishReason != "tool_calls" || msg.ResponseMeta.Usage == nil || msg.ResponseMeta.Usage.TotalTokens != 7) {
				return nil, errors.New("stream metadata lost")
			}
			s.messages = append(s.messages, msg)
			return s, nil
		}
		must(t, g.AddLambdaNode(name, compose.InvokableLambda(plan)))
		must(t, g.AddEdge(prev, name))
		prev = name
		if round == 2 {
			break
		}
		execute := func(ctx context.Context, s *scenario) (*scenario, error) {
			msg := s.messages[len(s.messages)-1]
			if len(msg.ToolCalls) != 2 {
				return nil, errors.New("missing declarations")
			}
			// Replay serially, in reverse historical finish order. Restore the
			// declaration order before passing the replies to the next model.
			var replies []*schema.Message
			if s.run.Mode() == as.ModeReplay {
				replies = make([]*schema.Message, 2)
				order := []int{0, 1}
				if s.reverse[round] {
					order = []int{1, 0}
				}
				for _, i := range order {
					single := *msg
					single.ToolCalls = msg.ToolCalls[i : i+1]
					out, err := node.Invoke(ctx, &single)
					if err != nil {
						return nil, err
					}
					replies[i] = out[0]
				}
			} else {
				var err error
				replies, err = node.Invoke(ctx, msg)
				if err != nil {
					return nil, err
				}
			}
			if len(replies) != 2 || replies[0].Content != s.native(round) || replies[1].Content != s.registry(round) {
				return nil, errors.New("tool output mismatch")
			}
			s.messages = append(s.messages, replies...)
			return s, nil
		}
		prev = fmt.Sprintf("tools-%d", round)
		must(t, g.AddLambdaNode(prev, compose.InvokableLambda(execute)))
		must(t, g.AddEdge(name, prev))
	}
	must(t, g.AddEdge(prev, compose.END))
	graph, err := g.Compile(t.Context())
	must(t, err)
	return graph
}

func TestAcceptanceSharedGraph(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var tools atomic.Int32
	var entered atomic.Int32
	release := make(chan struct{})
	check := func(ctx context.Context, args string) (*scenario, int, error) {
		tools.Add(1)
		s := ctx.Value(scenarioKey{}).(*scenario)
		run, _ := RunFromContext(ctx)
		round := len(s.messages) / 3
		if run != s.run || run.Mode() == as.ModeReplay || args != s.args(round) {
			return nil, 0, errors.New("unexpected executor or wrong raw arguments")
		}
		if run.Mode() == as.ModeRecord && round == 0 {
			if entered.Add(1) == 6 {
				close(release)
			}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, 0, ctx.Err()
			}
		}
		return s, round, nil
	}
	registry := as.NewToolRegistry()
	must(t, registry.Register(as.ToolDefinition{Name: "registry", Parameters: []byte(`{"type":"object"}`)}, as.ToolExecutorFunc(func(ctx context.Context, r as.ToolCallRequest) (as.ToolResult, error) {
		s, round, err := check(ctx, string(r.Arguments))
		if err != nil {
			return as.ToolResult{}, err
		}
		if round == 1 {
			return as.ToolResult{Error: &as.ToolError{Code: "denied", Message: fmt.Sprintf("case %d", s.index)}}, nil
		}
		return as.ToolResult{Output: []byte(s.registry(round))}, nil
	})))
	list, err := ToolsFromRegistry(registry)
	must(t, err)
	native := &testTool{"native", func(ctx context.Context, args string, _ ...tool.Option) (string, error) {
		s, round, err := check(ctx, args)
		if err != nil {
			return "", err
		}
		return s.native(round), nil
	}}
	node, err := NewToolsNode(append(list, native), ToolConfig{})
	must(t, err)
	p := new(acceptanceProvider)
	graph := acceptanceGraph(t, p, node)
	store := new(recording.InMemoryRecorder).SDK()
	var sources [3]string
	var orders [3][2]bool
	for _, mode := range []as.Mode{as.ModeLive, as.ModeRecord, as.ModeReplay} {
		scope, err := as.NewScope(as.ScopeConfig{Mode: mode, Recorder: store, SnapshotReader: store})
		must(t, err)
		var wg sync.WaitGroup
		var runs [3]*as.Run
		for i := range 3 {
			run, err := scope.StartRun(ctx, as.RunOptions{ReplaySourceRunID: sources[i]})
			must(t, err)
			runs[i] = run
			wg.Add(1)
			go func() {
				defer wg.Done()
				s := &scenario{index: i, run: run, reverse: orders[i], messages: []*schema.Message{schema.UserMessage(fmt.Sprint(i))}}
				out, err := graph.Invoke(context.WithValue(ContextWithRun(ctx, run), scenarioKey{}, s), s)
				if err != nil {
					t.Error(mode, err)
					return
				}
				if len(out.messages) != 8 || out.messages[7].Content != fmt.Sprintf("case %d done", i) {
					t.Error("wrong final answer")
				}
			}()
		}
		wg.Wait()
		for i, run := range runs {
			must(t, run.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded}))
			if mode == as.ModeRecord {
				sources[i] = run.ID()
				events, err := store.Snapshot(ctx, run.ID())
				must(t, err)
				orders[i] = finishOrder(t, events)
			}
		}
		must(t, scope.Close())
		expected := int32(3)
		if mode == as.ModeReplay {
			expected = 0
		}
		if p.calls.Swap(0) != expected*3 || tools.Swap(0) != expected*4 {
			t.Fatal("unexpected real invocation count", mode)
		}
	}
}

func finishOrder(t *testing.T, events []as.ExecutionEvent) (order [2]bool) {
	var parent string
	models, ends := 0, 0
	for _, e := range events {
		switch e.Kind {
		case as.EventModelCallStarted:
			parent = e.CallID
			models++
		case as.EventToolCallFinished:
			var end struct {
				Identity struct{ SourceModelCallID, ToolCallID string }
			}
			must(t, json.Unmarshal(e.Payload, &end))
			if end.Identity.SourceModelCallID != parent || models != ends/2+1 {
				t.Fatal("wrong model origin")
			}
			if ends%2 == 0 {
				order[ends/2] = end.Identity.ToolCallID == "a"
			}
			ends++
		}
	}
	if models != 3 || ends != 4 {
		t.Fatal(models, ends)
	}
	return
}
