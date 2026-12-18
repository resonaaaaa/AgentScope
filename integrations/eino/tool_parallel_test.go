package eino

import (
	"context"

	"sync"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

// All eight executions must overlap, including the two calls from each
// streamed message. Every model response deliberately reuses IDs a and b.
func TestParallelToolOrigins(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type origin struct {
		run *as.Run
		ref as.ModelCallRef
	}
	type invocation struct {
		origin
		msg *schema.Message
	}
	type observed struct {
		origin
		args string
	}
	entered := make(chan observed, 8)
	release := make(chan struct{})
	invoke := func(ctx context.Context, args string, _ ...tool.Option) (string, error) {
		run, _ := RunFromContext(ctx)
		ref, _ := ctx.Value(modelRefKey).(as.ModelCallRef)
		entered <- observed{origin{run, ref}, args}
		select {
		case <-release:
			return args, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	node, err := NewToolsNode([]tool.BaseTool{&testTool{"first", invoke}, &testTool{"second", invoke}}, ToolConfig{})
	must(t, err)
	planner, err := NewChatModel(streamFunc(func(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
		return schema.StreamReaderFromArray(frames()), nil
	}), Config{Model: "stream"})
	must(t, err)
	scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeRecord, Recorder: new(recording.InMemoryRecorder).SDK()})
	must(t, err)
	var jobs []invocation
	var runs []*as.Run
	want := map[observed]bool{}
	for range 2 {
		run, err := scope.StartRun(ctx, as.RunOptions{})
		must(t, err)
		runs = append(runs, run)
		for _, key := range []as.ModelInvocationKey{"one", "two"} {
			reader, err := planner.Stream(callContext(ctx, run, key), nil)
			must(t, err)
			msg, err := schema.ConcatMessageStream(reader)
			must(t, err)
			ref, ok := ModelCallRefFromMessage(msg)
			if !ok {
				t.Fatal("missing streamed origin")
			}
			source := origin{run, ref}
			jobs = append(jobs, invocation{source, msg})
			want[observed{source, "{}"}] = true
			want[observed{source, `{ "x":2 }`}] = true
		}
	}
	var wg sync.WaitGroup
	for _, job := range jobs {
		wg.Go(func() {
			out, err := node.Invoke(ContextWithRun(ctx, job.run), job.msg)
			if err != nil {
				t.Error(err)
				return
			}
			if len(out) != 2 || out[0].ToolCallID != "a" || out[0].Content != "{}" || out[1].ToolCallID != "b" || out[1].Content != `{ "x":2 }` {
				t.Error(out)
			}
		})
	}
	for range 8 {
		select {
		case got := <-entered:
			if !want[got] {
				t.Error("unexpected origin", got)
			}
			delete(want, got)
		case <-ctx.Done():
			wg.Wait()
			t.Fatal("tool calls did not overlap", len(want))
		}
	}
	close(release)
	wg.Wait()
	for _, run := range runs {
		must(t, run.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded}))
	}
	must(t, scope.Close())
}
