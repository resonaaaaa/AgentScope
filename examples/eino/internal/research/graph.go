// Package research demonstrates a bounded Eino agent with stream and tool nodes.
package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	integration "github.com/resonaaaaa/AgentScope/integrations/eino"
)

const Question = "比较 Go 和 Rust 在高并发网络服务上的特点，给出选型建议。"
const prompt = "先并行调用 search_language、search_ecosystem、compare_benchmark 各一次。收到结果后单独调用 calculate 计算示例吞吐量提升百分比。最后用简短中文回答，注明数字仅为演示数据。"

type Result struct {
	RunID, Answer string
	Models, Tools int
	Status        as.RunStatus
}

type conversation struct {
	messages []*schema.Message
	log      io.Writer
	result   Result
}

type Agent struct {
	modelName string
	graph     compose.Runnable[*conversation, *conversation]
}

// New builds one graph reusable across runs. A nil provider is valid for offline replay.
func New(ctx context.Context, provider model.BaseChatModel, name string, node *integration.ToolsNode) (*Agent, error) {
	adapter, err := integration.NewChatModel(provider, integration.Config{Model: name})
	if err != nil {
		return nil, err
	}
	infos, err := node.ToolInfos()
	if err != nil {
		return nil, err
	}
	planner, err := adapter.WithTools(infos)
	if err != nil {
		return nil, err
	}
	g := compose.NewGraph[*conversation, *conversation]()
	plan := func(ctx context.Context, s *conversation) (*conversation, error) {
		key := as.ModelInvocationKey(fmt.Sprintf("planner/step-%d", s.result.Models+1))
		fmt.Fprintln(s.log, "[Model]", key)
		reader, err := planner.Stream(integration.ContextWithModelInvocationKey(ctx, key), s.messages)
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		var frames []*schema.Message
		for {
			frame, err := reader.Recv()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			fmt.Fprint(s.log, frame.Content)
			frames = append(frames, frame)
		}
		msg, err := schema.ConcatMessages(frames)
		if err != nil {
			return nil, err
		}
		if msg.Content != "" {
			fmt.Fprintln(s.log)
		}
		s.messages = append(s.messages, msg)
		s.result.Models++
		if len(msg.ToolCalls) == 0 {
			if msg.Content == "" {
				return nil, errors.New("empty final answer")
			}
			s.result.Answer = msg.Content
		}
		return s, nil
	}
	execute := func(ctx context.Context, s *conversation) (*conversation, error) {
		replies, err := node.Invoke(ctx, s.messages[len(s.messages)-1])
		if err != nil {
			return nil, err
		}
		for _, m := range replies {
			fmt.Fprintln(s.log, "[Tool]", m.ToolName, m.ToolCallID, m.Content)
		}
		s.messages = append(s.messages, replies...)
		s.result.Tools += len(replies)
		return s, nil
	}
	route := compose.NewGraphBranch(func(_ context.Context, s *conversation) (string, error) {
		if len(s.messages[len(s.messages)-1].ToolCalls) > 0 {
			return "tools", nil
		}
		return compose.END, nil
	}, map[string]bool{"tools": true, compose.END: true})
	if err = g.AddLambdaNode("planner", compose.InvokableLambda(plan)); err != nil {
		return nil, err
	}
	if err = g.AddLambdaNode("tools", compose.InvokableLambda(execute)); err != nil {
		return nil, err
	}
	if err = g.AddEdge(compose.START, "planner"); err != nil {
		return nil, err
	}
	if err = g.AddBranch("planner", route); err != nil {
		return nil, err
	}
	if err = g.AddEdge("tools", "planner"); err != nil {
		return nil, err
	}
	graph, err := g.Compile(ctx, compose.WithMaxRunSteps(11))
	if err != nil {
		return nil, err
	}
	return &Agent{graph: graph, modelName: name}, nil
}

var ErrIncompleteReplay = errors.New("unconsumed replay calls")

// Run owns one scope and run. Replay requires an immutable snapshot.
func (a *Agent) Run(ctx context.Context, cfg as.ScopeConfig, source, question string, log io.Writer) (result Result, err error) {
	scope, err := as.NewScope(cfg)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, scope.Close()) }()
	config, _ := json.Marshal(map[string]string{"model": a.modelName, "prompt": prompt})
	run, err := scope.StartRun(ctx, as.RunOptions{ReplaySourceRunID: source, AgentType: "research", AgentVersion: "1", Input: as.TextEvidence(question), Config: config})
	if err != nil {
		return result, err
	}
	if log == nil {
		log = io.Discard
	}
	fmt.Fprintln(log, "Run started", run.ID())
	state := &conversation{log: log, result: Result{RunID: run.ID()}, messages: []*schema.Message{schema.SystemMessage(prompt), schema.UserMessage(question)}}
	_, err = a.graph.Invoke(integration.ContextWithRun(ctx, run), state)
	result = state.result
	if err == nil && cfg.Mode == as.ModeReplay {
		var history []as.ExecutionEvent
		history, err = cfg.SnapshotReader.Snapshot(ctx, source)
		if err == nil {
			err = checkConsumed(history, result)
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	outcome := as.RunOutcome{Status: as.RunStatusSucceeded}
	if err == nil {
		outcome.Output = as.TextEvidence(result.Answer)
	} else {
		outcome.Status = as.RunStatusFailed
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			outcome.Status = as.RunStatusCancelled
		}
		outcome.Error = &as.RunError{Kind: "agent", Code: "graph", Message: "research graph did not complete"}
	}
	// Eino may return on cancellation before the last stream has released its operation.
	deadline := time.Now().Add(5 * time.Second)
	for {
		finishErr := run.Finish(ctx, outcome)
		if !errors.Is(finishErr, as.ErrRunHasActiveOperations) || time.Now().After(deadline) {
			if finishErr != nil {
				return result, errors.Join(err, finishErr)
			}
			break
		}
		time.Sleep(time.Millisecond)
	}
	result.Status = outcome.Status
	fmt.Fprintf(log, "Status: %s  Model Calls: %d  Tool Calls: %d\n", result.Status, result.Models, result.Tools)
	return result, err
}

// The SDK validates identities and forbids reuse. Every successful planner
// step and tool reply therefore consumes one distinct historical start.
func checkConsumed(history []as.ExecutionEvent, result Result) error {
	var models, tools int
	for _, e := range history {
		switch e.Kind {
		case as.EventModelCallStarted:
			models++
		case as.EventToolCallStarted:
			tools++
		}
	}
	if result.Models != models || result.Tools != tools {
		return fmt.Errorf("%w: models %d/%d, tools %d/%d", ErrIncompleteReplay, result.Models, models, result.Tools, tools)
	}
	return nil
}
