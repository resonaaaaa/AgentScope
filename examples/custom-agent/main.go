// A two-round agent. Only the application owns scheduling and message order.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
	"github.com/resonaaaaa/AgentScope/storage/memory"
)

type options struct {
	lifecycle, registry, reverse, split, changed bool
}

// These two methods stand in for an existing application client.
type client struct {
	options
	models, tools atomic.Int32
}

func (c *client) plan() []as.ToolCall {
	c.models.Add(1)
	first := "1"
	if c.changed {
		first = "3"
	}
	return []as.ToolCall{
		{ID: "left", Name: "square", Arguments: []byte(`{"n":` + first + "}")},
		{ID: "right", Name: "square", Arguments: []byte(`{"n":2}`)},
	}
}
func (c *client) answer(messages []as.Message) string {
	c.models.Add(1)
	return messages[2].Content + "," + messages[3].Content
}

func (c *client) Call(_ context.Context, req as.ModelRequest) (as.ModelResponse, error) {
	return as.ModelResponse{Message: as.Message{Role: as.RoleAssistant, Content: c.answer(req.Messages)}, FinishReason: as.FinishReasonStop, Usage: &as.Usage{PromptTokens: 4, CompletionTokens: 1, TotalTokens: 5}}, nil
}

type reader struct{ frames []as.Chunk }

func (r *reader) Recv() (as.Chunk, error) {
	if len(r.frames) == 0 {
		return as.Chunk{}, io.EOF
	}
	f := r.frames[0]
	r.frames = r.frames[1:]
	return f, nil
}
func (*reader) Close() error { return nil } // Recv never blocks.
func (c *client) GenerateStream(context.Context, as.ModelRequest) (as.ModelStream, error) {
	cut := 1
	if c.split {
		cut = 5
	}
	frames := make([]as.Chunk, 3)
	for i, call := range c.plan() {
		frames[0].Delta.ToolCalls = append(frames[0].Delta.ToolCalls, as.ToolCallDelta{Index: i, ID: call.ID, Name: call.Name, ArgumentsDelta: string(call.Arguments[:cut])})
		frames[1].Delta.ToolCalls = append(frames[1].Delta.ToolCalls, as.ToolCallDelta{Index: i, ArgumentsDelta: string(call.Arguments[cut:])})
	}
	reason := as.FinishReasonToolCall
	frames[1].FinishReason = &reason
	frames[2].Usage = &as.Usage{PromptTokens: 3, CompletionTokens: 2, TotalTokens: 5}
	return &reader{frames}, nil
}

func (c *client) Execute(_ context.Context, req as.ToolCallRequest) (as.ToolResult, error) {
	c.tools.Add(1)
	var in struct{ N int }
	if err := json.Unmarshal(req.Arguments, &in); err != nil {
		return as.ToolResult{}, err
	}
	output, err := json.Marshal(in.N * in.N)
	return as.ToolResult{Output: output}, err
}

type model interface {
	as.StreamingModel
	as.ModelExecutor
}

type agent struct {
	provider model
	*client
	scope  *as.Scope
	run    *as.Run
	frames []as.Chunk
}

func (a *agent) stream(ctx context.Context, req as.ModelRequest) (resp as.ModelResponse, ref as.ModelCallRef, err error) {
	if a.lifecycle {
		return as.ModelResponse{Message: as.Message{Role: as.RoleAssistant, ToolCalls: a.plan()}}, ref, nil
	}
	st, ref, err := a.run.StreamModelCall(ctx, req, a.provider, as.ModelCallOptions{InvocationKey: "planner/step-1"})
	if err != nil {
		return resp, ref, err
	}
	defer func() { err = errors.Join(err, st.Close()) }()
	for {
		chunk, readErr := st.Recv()
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return resp, ref, readErr
		}
		a.frames = append(a.frames, chunk)
	}
	resp, err = st.Result()
	return
}

// A barrier makes both tool intervals overlap. The second finisher waits for
// the first ExecuteTool to return, including its Finished write.
func (a *agent) parallel(ctx context.Context, ref as.ModelCallRef, calls []as.ToolCall) ([]as.Message, error) {
	if len(calls) != 2 {
		return nil, errors.New("expected two tool declarations")
	}
	var exec as.ToolExecutor = a.client
	if a.registry {
		exec = a.scope.ToolRegistry()
	}
	first := 0
	if a.reverse {
		first = 1
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	entered := make(chan struct{})
	done := make(chan struct{})
	results := make([]as.Message, 2)
	var errs [2]error
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Go(func() {
			if i == first {
				defer close(done)
			}
			if a.run.Mode() == as.ModeReplay && i != first {
				<-done
			}
			wrapper := as.ToolExecutorFunc(func(ctx context.Context, req as.ToolCallRequest) (as.ToolResult, error) {
				if i != first {
					close(entered)
				}
				wait := done
				if i == first {
					wait = entered
				}
				select {
				case <-ctx.Done():
					return as.ToolResult{}, ctx.Err()
				case <-wait:
				}
				return exec.Execute(ctx, req)
			})
			var result as.ToolResult
			if a.lifecycle {
				result, errs[i] = wrapper.Execute(ctx, as.ToolCallRequest{Name: call.Name, Arguments: call.Arguments})
			} else {
				out, err := a.run.ExecuteTool(ctx, ref, call, wrapper)
				result, errs[i] = out.Result, err
			}
			if result.Error != nil {
				errs[i] = errors.New("square failed")
			}
			if errs[i] != nil {
				cancel()
			}
			results[i] = as.Message{Role: as.RoleTool, ToolCallID: call.ID, Content: string(result.Output)}
		})
	}
	wg.Wait()
	return results, errors.Join(errs[:]...)
}

func (a *agent) loop(ctx context.Context) (string, error) {
	req := as.ModelRequest{Model: "local", Messages: []as.Message{{Role: as.RoleUser, Content: "Square two numbers"}}, Tools: a.scope.ToolRegistry().Definitions()}
	plan, ref, err := a.stream(ctx, req)
	if err != nil {
		return "", err
	}
	replies, err := a.parallel(ctx, ref, plan.Message.ToolCalls)
	if err != nil {
		return "", err
	}
	req.Messages = append(req.Messages, plan.Message)
	req.Messages = append(req.Messages, replies...)
	if a.lifecycle {
		return a.answer(req.Messages), nil
	}
	resp, _, err := a.run.ModelCall(ctx, req, a.provider, as.ModelCallOptions{InvocationKey: "planner/step-2"})
	return resp.Message.Content, err
}

func (a *agent) execute(ctx context.Context, cfg as.ScopeConfig, source string) (answer string, err error) {
	if a.provider == nil {
		a.provider = a.client
	}
	registry := as.NewToolRegistry()
	err = registry.Register(as.ToolDefinition{Name: "square", Description: "Square a number", Parameters: []byte(`{"type":"object","properties":{"n":{"type":"integer"}}}`)}, a.client)
	if err != nil {
		return "", err
	}
	cfg.ToolRegistry = registry
	a.scope, err = as.NewScope(cfg)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, a.scope.Close()) }()
	a.run, err = a.scope.StartRun(ctx, as.RunOptions{ReplaySourceRunID: source, Input: as.TextEvidence("calculate"), Config: []byte("{}"), AgentType: "calculator", AgentVersion: "1"})
	if err != nil {
		return "", err
	}
	answer, execErr := a.loop(ctx)
	want := "1,4"
	if a.changed {
		want = "9,4"
	}
	if execErr == nil && answer != want {
		execErr = errors.New("unexpected answer")
	}
	outcome := as.RunOutcome{Status: as.RunStatusSucceeded, Output: as.TextEvidence(answer)}
	if execErr != nil {
		outcome = as.RunOutcome{Status: as.RunStatusFailed, Error: &as.RunError{Kind: "agent", Code: "agent", Message: "execution failed"}}
		if errors.Is(execErr, context.Canceled) || errors.Is(execErr, context.DeadlineExceeded) {
			outcome.Status = as.RunStatusCancelled
		}
	}
	finishErr := a.run.Finish(ctx, outcome)
	if finishErr != nil {
		finishErr = fmt.Errorf("finish: %w", finishErr)
	}
	return answer, errors.Join(execErr, finishErr)
}

func run(ctx context.Context, o options, in, out string) error {
	a := &agent{client: &client{options: o}}
	store := memory.New()
	cfg := as.ScopeConfig{Mode: as.ModeRecord, Recorder: store}
	var source string
	if in != "" {
		if out != "" || o.lifecycle {
			return errors.New("replay requires a call recording and no output path")
		}
		f, err := os.Open(in)
		if err != nil {
			return err
		}
		snapshot, err := snapshotfile.LoadSDKSnapshot(ctx, f)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		source = snapshot.RunID()
		cfg = as.ScopeConfig{Mode: as.ModeReplay, SnapshotReader: snapshot}
	}
	answer, err := a.execute(ctx, cfg, source)
	if err != nil {
		return err
	}
	if in != "" {
		if a.models.Load() != 0 || a.tools.Load() != 0 {
			return errors.New("unexpected backend invocation during replay")
		}
	} else {
		events, err := store.Snapshot(ctx, a.run.ID())
		if err != nil {
			return err
		}
		if out != "" {
			f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			if err = errors.Join(snapshotfile.WriteSDKSnapshot(f, events), f.Close()); err != nil {
				return err
			}
		}
		fmt.Printf("events=%d ", len(events))
	}
	fmt.Printf("answer=%s frames=%d model_exec=%d tool_exec=%d\n", answer, len(a.frames), a.models.Load(), a.tools.Load())
	return nil
}
func main() {
	var o options
	flag.BoolVar(&o.lifecycle, "lifecycle", false, "observe only Run boundaries")
	flag.BoolVar(&o.registry, "registry", false, "dispatch via registry")
	flag.BoolVar(&o.reverse, "reverse", false, "finish the right tool first")
	flag.BoolVar(&o.split, "split", false, "change argument fragmentation")
	flag.BoolVar(&o.changed, "changed", false, "square 3 instead of 1")
	out := flag.String("record", "", "new SDK snapshot path")
	in := flag.String("replay", "", "read an SDK snapshot")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	err := run(ctx, o, *in, *out)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
