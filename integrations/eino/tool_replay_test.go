package eino

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

func TestMixedToolsRecordReplay(t *testing.T) {
	ctx := t.Context()
	registry := as.NewToolRegistry()
	var executions atomic.Int32
	const raw = `{ "x": 2 }`
	exec := as.ToolExecutorFunc(func(_ context.Context, req as.ToolCallRequest) (as.ToolResult, error) {
		if executions.Add(1) > 3 {
			return as.ToolResult{}, errors.New("unexpected registry execution")
		}
		if req.Name == "deny" {
			return as.ToolResult{Error: &as.ToolError{Code: "403", Message: "denied"}}, nil
		}
		if string(req.Arguments) != raw {
			return as.ToolResult{}, errors.New("changed arguments")
		}
		return as.ToolResult{Output: []byte(` { "x": 2 } `)}, nil
	})
	def := as.ToolDefinition{Name: "lookup", Description: "lookup by x", Parameters: []byte(`{"type":"object","properties":{"x":{"type":"integer"}},"required":["x"]}`)}
	must(t, registry.Register(def, exec))
	must(t, registry.Register(as.ToolDefinition{Name: "deny", Parameters: []byte("{}")}, exec))
	tools, err := ToolsFromRegistry(registry)
	must(t, err)
	must(t, registry.Register(as.ToolDefinition{Name: "late", Parameters: []byte("{}")}, exec))
	native := &testTool{"native", func(context.Context, string, ...tool.Option) (string, error) {
		if executions.Add(1) > 3 {
			return "", errors.New("unexpected native execution")
		}
		return `{"x":2}`, nil
	}}
	node, err := NewToolsNode(append(tools, native), ToolConfig{})
	must(t, err)
	infos, err := node.ToolInfos()
	must(t, err)
	if len(infos) != 3 || infos[0].Name != "lookup" || infos[1].Name != "deny" || infos[2].Name != "native" {
		t.Fatal(infos)
	}
	infos[0].Name = "mutated"
	planner := planModel(t, node, toolCall("n", "native", "{}"), toolCall("r", "lookup", raw), toolCall("d", "deny", "{}"), toolCall("missing", "native", "{}"))
	bound := planner.(*ChatModel)
	if !reflect.DeepEqual(bound.tools, node.definitions) || bound.tools[0].Description != def.Description {
		t.Fatal(bound.tools)
	}
	var original, roundTrip any
	must(t, json.Unmarshal(def.Parameters, &original))
	must(t, json.Unmarshal(bound.tools[0].Parameters, &roundTrip))
	if !reflect.DeepEqual(original, roundTrip) {
		t.Fatal(roundTrip)
	}
	graph := compose.NewGraph[*schema.Message, []*schema.Message]()
	must(t, graph.AddLambdaNode("tools", compose.InvokableLambdaWithOption(node.Invoke)))
	must(t, graph.AddEdge(compose.START, "tools"))
	must(t, graph.AddEdge("tools", compose.END))
	runnable, err := graph.Compile(ctx)
	must(t, err)
	store := new(recording.InMemoryRecorder).SDK()
	scope, run := newRun(t, as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}, "")
	msg, err := planner.Generate(callContext(ctx, run, "plan"), nil)
	must(t, err)
	msg.ToolCalls = msg.ToolCalls[:3]
	out, err := runnable.Invoke(ContextWithRun(ctx, run), msg)
	must(t, err)
	want := map[string]string{"n": `{"x":2}`, "r": `{"x":2}`, "d": `{"error":{"code":"403","message":"denied"}}`}
	if len(out) != 3 {
		t.Fatal(out)
	}
	for i, m := range out {
		if m.ToolCallID != msg.ToolCalls[i].ID || m.Content != want[m.ToolCallID] {
			t.Fatal(m)
		}
	}
	finish(t, scope, run)
	events, err := store.Snapshot(ctx, run.ID())
	must(t, err)
	started, finished := map[string]string{}, map[string]bool{}
	ref, _ := ModelCallRefFromMessage(msg)
	for _, e := range events {
		if e.Kind != as.EventToolCallStarted && e.Kind != as.EventToolCallFinished {
			continue
		}
		var payload struct {
			Identity struct{ SourceModelCallID, ToolCallID string }
			Result   *as.ToolResult
		}
		must(t, json.Unmarshal(e.Payload, &payload))
		id := payload.Identity.ToolCallID
		if payload.Identity.SourceModelCallID != ref.ID() || want[id] == "" {
			t.Fatal(payload.Identity)
		}
		if e.Kind == as.EventToolCallStarted {
			if started[id] != "" {
				t.Fatal("duplicate start", id)
			}
			started[id] = e.CallID
			continue
		}
		if finished[id] || started[id] != e.CallID || payload.Result == nil {
			t.Fatal("bad finish", id)
		}
		finished[id] = true
		result := payload.Result
		if id == "d" {
			if result.Error == nil || result.Error.Code != "403" {
				t.Fatal(result)
			}
		} else if (id == "n" && string(result.Output) != `"{\"x\":2}"`) || (id == "r" && string(result.Output) != want[id]) {
			t.Fatal(id, string(result.Output))
		}
	}
	if len(finished) != 3 {
		t.Fatal(finished)
	}
	replayScope, replay := newRun(t, as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: store}, run.ID())
	replayCtx := ContextWithRun(ctx, replay)
	history, err := planner.Generate(callContext(ctx, replay, "plan"), nil)
	must(t, err)
	calls := history.ToolCalls
	history.ToolCalls = calls[3:]
	_, err = node.Invoke(replayCtx, history)
	requireError(t, err, as.ErrReplayMismatch)
	for i := 2; i >= 0; i-- {
		history.ToolCalls = calls[i : i+1]
		replies, err := runnable.Invoke(replayCtx, history)
		must(t, err)
		if len(replies) != 1 || replies[0].ToolCallID != calls[i].ID || replies[0].Content != out[i].Content {
			t.Fatal(replies)
		}
	}
	_, err = node.Invoke(replayCtx, history)
	requireError(t, err, as.ErrReplayAlreadyConsumed)
	finish(t, replayScope, replay)
	if executions.Load() != 3 || bound.underlying.(*fakeModel).calls.Load() != 1 {
		t.Fatal("unexpected real calls")
	}
}
