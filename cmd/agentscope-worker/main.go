// Command agentscope-worker runs the local echo agent using SDK recording.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	"github.com/resonaaaaa/AgentScope/storage/mysql"
	"github.com/resonaaaaa/AgentScope/worker"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := godotenv.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("failed to load .env file")
	}
	addr := flag.String("runtime", "http://127.0.0.1:8080", "Runtime base URL")
	n := flag.Int("concurrency", 1, "maximum active executions")
	grace := flag.Duration("shutdown-grace", 30*time.Second, "time to finish active attempts before cancellation")
	migrate := flag.Bool("migrate", false, "apply SDK recording migrations and exit")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dsn := os.Getenv("AGENTSCOPE_RECORDING_DSN")
	if dsn == "" {
		return errors.New("AGENTSCOPE_RECORDING_DSN required")
	}
	if *migrate {
		if mysql.MigrateUp(ctx, dsn) != nil {
			return errors.New("recording migration failed")
		}
		return nil
	}
	defer telemetry.Configure(ctx, "agentscope-worker")()
	telemetry.InitWorkerCounters(ctx)
	store, err := mysql.Open(ctx, dsn)
	if err != nil {
		return errors.New("recording database unavailable")
	}
	defer store.Close()
	registry := new(worker.Registry)
	key := worker.AgentKey{Type: "echo", Version: "1", SchemaVersion: "1"}
	if err = registry.Register(key, worker.FactoryFunc(newEcho)); err != nil {
		return err
	}
	return worker.Run(ctx, worker.Config{RuntimeURL: *addr, Token: os.Getenv("AGENTSCOPE_WORKER_TOKEN"), Concurrency: *n, ShutdownGrace: *grace, Registry: registry, Recorder: store})
}

type echo struct {
	DelayMS    int  `json:"delay_ms"`
	Checkpoint bool `json:"checkpoint"`
}

func newEcho(_ context.Context, config json.RawMessage) (worker.Agent, error) {
	var a echo
	if json.Unmarshal(config, &a) != nil || a.DelayMS < 0 || a.DelayMS > 300000 {
		return nil, &worker.AgentError{Code: "invalid_config", Message: "delay_ms must be between 0 and 300000"}
	}
	return a, nil
}

// Use a deterministic model and tool so the example runs without provider credentials.
func (a echo) Execute(ctx context.Context, input json.RawMessage, e *worker.Execution) (json.RawMessage, error) {
	if a.Checkpoint {
		if cp := e.Checkpoint().Resume(); cp != nil {
			return cp.State, nil
		}
	}
	args, err := json.Marshal(map[string]json.RawMessage{"input": input})
	if err != nil {
		return nil, err
	}
	model := as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
		call := as.ToolCall{ID: "echo-1", Name: "echo", Arguments: args}
		return as.ModelResponse{Message: as.Message{Role: as.RoleAssistant, ToolCalls: []as.ToolCall{call}}, FinishReason: as.FinishReasonToolCall}, nil
	})
	req := as.ModelRequest{Model: "local-echo", Messages: []as.Message{{Role: as.RoleUser, Content: string(input)}}}
	resp, ref, err := e.ModelCall(ctx, req, model, as.ModelCallOptions{InvocationKey: "plan"})
	if err != nil {
		return nil, err
	}
	tool := as.ToolExecutorFunc(func(ctx context.Context, c as.ToolCallRequest) (as.ToolResult, error) {
		var v struct {
			Input json.RawMessage `json:"input"`
		}
		if err := json.Unmarshal(c.Arguments, &v); err != nil {
			return as.ToolResult{}, err
		}
		if a.Checkpoint {
			return as.ToolResult{Output: v.Input}, nil
		}
		select {
		case <-ctx.Done():
			return as.ToolResult{}, ctx.Err()
		case <-time.After(time.Duration(a.DelayMS) * time.Millisecond):
		}
		return as.ToolResult{Output: v.Input}, nil
	})
	result, err := e.ExecuteTool(ctx, ref, resp.Message.ToolCalls[0], tool)
	if err == nil && a.Checkpoint {
		if _, err = e.Checkpoint().Save(ctx, result.Result.Output); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(a.DelayMS) * time.Millisecond):
		}
	}
	return result.Result.Output, err
}
