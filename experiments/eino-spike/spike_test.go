package spike

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

type mockModel struct{ tools []*schema.ToolInfo }

var _ model.ToolCallingChatModel = (*mockModel)(nil)

func (m *mockModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return schema.AssistantMessage(m.tools[0].Name, nil), nil
}

func (m *mockModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m *mockModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return &mockModel{tools: tools}, nil
}

func TestChatModel(t *testing.T) {
	base := &mockModel{}
	var wg sync.WaitGroup
	for _, name := range []string{"alpha", "beta"} {
		m, err := base.WithTools([]*schema.ToolInfo{{Name: name}})
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			msg, err := m.Generate(t.Context(), nil)
			if err != nil || msg.Content != name {
				t.Errorf("generate: %v %v", msg, err)
				return
			}
			sr, err := m.Stream(t.Context(), nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer sr.Close()
			msg, err = sr.Recv()
			if err != nil || msg.Content != name {
				t.Errorf("stream: %v %v", msg, err)
			}
			if _, err = sr.Recv(); err != io.EOF {
				t.Errorf("EOF: %v", err)
			}
		})
	}
	wg.Wait()
	if len(base.tools) != 0 {
		t.Fatal("base mutated")
	}
}

func TestStreamLifecycle(t *testing.T) {
	reader, writer := schema.Pipe[int](2)
	want := errors.New("provider error")
	writer.Send(0, want)
	writer.Send(42, nil)
	writer.Close()
	if _, err := reader.Recv(); !errors.Is(err, want) {
		t.Fatal(err)
	}
	if v, err := reader.Recv(); v != 42 || err != nil {
		t.Fatal(v, err)
	}
	if _, err := reader.Recv(); err != io.EOF {
		t.Fatal(err)
	}
	reader.Close()
	t.Log("Pipe allows Recv after an error; explicit Close after EOF")

	reader, writer = schema.Pipe[int](0)
	done := make(chan error, 1)
	go func() { _, err := reader.Recv(); done <- err }()
	reader.Close()
	select {
	case err := <-done:
		t.Fatalf("unexpected autonomous Recv completion: %v", err)
	case <-time.After(30 * time.Millisecond):
		t.Log("reader.Close alone does not unblock Recv")
	}
	if !writer.Send(1, nil) {
		t.Fatal("writer did not observe reader closure")
	}
	writer.Close()
	select {
	case err := <-done:
		if err != io.EOF {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("writer close did not release Recv")
	}
}

func message(ref string) *schema.Message {
	return &schema.Message{Role: schema.Assistant, Extra: map[string]any{"spike.ref": ref}, ToolCalls: []schema.ToolCall{
		{ID: "one", Function: schema.FunctionCall{Name: "echo", Arguments: `{ "n":1 }`}},
		{ID: "two", Function: schema.FunctionCall{Name: "echo", Arguments: `{ "n":2 }`}},
	}}
}

func TestStreamMetadata(t *testing.T) {
	idx := 0
	m := message("model-1")
	call := m.ToolCalls[0]
	call.Index = &idx
	call.Function.Arguments = "{"
	a := &schema.Message{Role: schema.Assistant, Extra: m.Extra, ToolCalls: []schema.ToolCall{call}}
	b := &schema.Message{ToolCalls: []schema.ToolCall{{Index: &idx, Function: schema.FunctionCall{Arguments: "}"}}}, ResponseMeta: &schema.ResponseMeta{FinishReason: "tool_calls", Usage: &schema.TokenUsage{TotalTokens: 3}}}
	merged, err := schema.ConcatMessageStream(schema.StreamReaderFromArray([]*schema.Message{a, b}))
	if err != nil {
		t.Fatal(err)
	}
	if merged.Extra["spike.ref"] != "model-1" || len(merged.ToolCalls) != 1 || merged.ToolCalls[0].Function.Arguments != "{}" || merged.ResponseMeta.FinishReason != "tool_calls" || merged.ResponseMeta.Usage.TotalTokens != 3 {
		t.Fatalf("merge: %+v", merged)
	}
	copy := *merged
	if copy.Extra["spike.ref"] != "model-1" {
		t.Fatal("copy lost ref")
	}
	t.Log("message Extra, tool arguments, usage and finish reason survived concat and copy")
}

type contextKey string

const runKey contextKey = "run"
const refKey contextKey = "ref"
const invocationKey contextKey = "invocation"

type mockTool struct {
	seen    chan string
	release chan struct{}
}

func (m *mockTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "echo"}, nil
}
func (m *mockTool) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	m.seen <- fmt.Sprintf("%s/%s/%s/%s", ctx.Value(runKey), ctx.Value(refKey), compose.GetToolCallID(ctx), args)
	select {
	case <-m.release:
		return args, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestGraphTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	mock := &mockTool{make(chan string, 4), make(chan struct{})}
	middleware := make(chan string, 4)
	node, err := compose.NewToolNode(ctx, &compose.ToolsNodeConfig{Tools: []tool.BaseTool{mock}, ToolCallMiddlewares: []compose.ToolMiddleware{{Invokable: func(next compose.InvokableToolEndpoint) compose.InvokableToolEndpoint {
		return func(ctx context.Context, in *compose.ToolInput) (*compose.ToolOutput, error) {
			middleware <- fmt.Sprintf("%s/%s/%s/%s/%s", ctx.Value(runKey), ctx.Value(refKey), in.CallID, in.Name, in.Arguments)
			return next(ctx, in)
		}
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	g := compose.NewGraph[*schema.Message, []*schema.Message]()
	// The node boundary has the message and can attach its reference to context.
	err = g.AddLambdaNode("bridge", compose.InvokableLambda(func(ctx context.Context, msg *schema.Message) ([]*schema.Message, error) {
		if ctx.Value(invocationKey) != "planner/0" {
			return nil, errors.New("lost invocation key")
		}
		return node.Invoke(context.WithValue(ctx, refKey, msg.Extra["spike.ref"]), msg)
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err = g.AddEdge(compose.START, "bridge"); err != nil {
		t.Fatal(err)
	}
	if err = g.AddEdge("bridge", compose.END); err != nil {
		t.Fatal(err)
	}
	runnable, err := g.Compile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, name := range []string{"run-a", "run-b"} {
		wg.Go(func() {
			c := context.WithValue(context.WithValue(ctx, runKey, name), invocationKey, "planner/0")
			out, err := runnable.Invoke(c, message(name+"-model"))
			if err != nil || len(out) != 2 || out[0].ToolCallID != "one" || out[1].ToolCallID != "two" {
				t.Errorf("graph result: %v %v", out, err)
			}
		})
	}
	defer wg.Wait()
	for _, observations := range []struct {
		ch         chan string
		middleware bool
	}{{mock.seen, false}, {middleware, true}} {
		expected := map[string]bool{}
		for _, run := range []string{"run-a", "run-b"} {
			for i, id := range []string{"one", "two"} {
				name := ""
				if observations.middleware {
					name = "/echo"
				}
				expected[fmt.Sprintf("%s/%s-model/%s%s/{ \"n\":%d }", run, run, id, name, i+1)] = true
			}
		}
		for range 4 {
			select {
			case observed := <-observations.ch:
				if !expected[observed] {
					t.Errorf("unexpected identity: %s", observed)
				}
				delete(expected, observed)
				t.Log(observed)
			case <-ctx.Done():
				close(mock.release)
				t.Fatal("tools did not execute concurrently")
			}
		}
	}
	close(mock.release)
}

func TestToolResultEncoding(t *testing.T) {
	for _, input := range []string{"hello", `{"a":1}`, "", "123", "null"} {
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		var output string
		if err = json.Unmarshal(data, &output); err != nil || output != input {
			t.Fatal(output, err)
		}
		t.Logf("%q -> %s", input, data)
	}
	want := errors.New("execution failure")
	for _, failure := range []bool{false, true} {
		mock := &mockTool{make(chan string, 1), make(chan struct{})}
		close(mock.release)
		node, err := compose.NewToolNode(t.Context(), &compose.ToolsNodeConfig{
			Tools: []tool.BaseTool{mock},
			ToolCallMiddlewares: []compose.ToolMiddleware{{Invokable: func(compose.InvokableToolEndpoint) compose.InvokableToolEndpoint {
				return func(context.Context, *compose.ToolInput) (*compose.ToolOutput, error) {
					if failure {
						return nil, want
					}
					return &compose.ToolOutput{Result: "business error"}, nil
				}
			}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		msg := message("ref")
		msg.ToolCalls = msg.ToolCalls[:1]
		out, err := node.Invoke(t.Context(), msg)
		if failure {
			if err == nil {
				t.Fatal("execution error was swallowed")
			}
			t.Logf("execution error: %v; errors.Is=%t", err, errors.Is(err, want))
		} else if err != nil || len(out) != 1 || out[0].Content != "business error" {
			t.Fatalf("middleware result: %v %v", out, err)
		}
		if len(mock.seen) != 0 {
			t.Fatal("replacement middleware invoked the underlying tool")
		}
	}
}
