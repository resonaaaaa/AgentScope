// Command agentscope-demo-worker runs both echo/1/1 and research/1/1 for the M5.5 full demonstration mode.
// Research tasks use the real DeepSeek provider when DEEPSEEK_API_KEY is configured, and never silently
// fabricate model output or token usage unless -allow-deterministic-research is explicitly passed for tests.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/telemetry"
	"github.com/resonaaaaa/AgentScope/provider/deepseek"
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
	n := flag.Int("concurrency", 2, "maximum active executions")
	grace := flag.Duration("shutdown-grace", 30*time.Second, "time to finish active attempts before cancellation")
	migrate := flag.Bool("migrate", false, "apply SDK recording migrations and exit")
	allowDeterministic := flag.Bool("allow-deterministic-research", false, "allow deterministic local research model when DEEPSEEK_API_KEY is unset (for automated tests only)")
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

	var realModel as.ModelExecutor
	modelName := strings.TrimSpace(os.Getenv("RESEARCH_MODEL"))
	if modelName == "" {
		modelName = "deepseek-chat"
	}
	if apiKey := strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY")); apiKey != "" {
		client, err := deepseek.NewClient(apiKey, strings.TrimSpace(os.Getenv("DEEPSEEK_BASE_URL")), nil)
		if err != nil {
			return errors.New("invalid DeepSeek provider configuration")
		}
		adapter, err := deepseek.NewAdapter(client)
		if err != nil {
			return err
		}
		realModel = adapter
	}

	registry := new(worker.Registry)
	if err := registry.Register(
		worker.AgentKey{Type: "echo", Version: "1", SchemaVersion: "1"},
		worker.FactoryFunc(newEcho),
	); err != nil {
		return err
	}
	if err := registry.Register(
		worker.AgentKey{Type: "research", Version: "1", SchemaVersion: "1"},
		worker.FactoryFunc(func(_ context.Context, raw json.RawMessage) (worker.Agent, error) {
			return newResearchAgent(raw, realModel, modelName, *allowDeterministic)
		}),
	); err != nil {
		return err
	}

	return worker.Run(ctx, worker.Config{
		RuntimeURL:    *addr,
		Token:         os.Getenv("AGENTSCOPE_WORKER_TOKEN"),
		Concurrency:   *n,
		ShutdownGrace: *grace,
		Registry:      registry,
		Recorder:      store,
	})
}

type echoAgent struct {
	DelayMS    int  `json:"delay_ms"`
	Checkpoint bool `json:"checkpoint"`
}

func newEcho(_ context.Context, config json.RawMessage) (worker.Agent, error) {
	var a echoAgent
	if json.Unmarshal(config, &a) != nil || a.DelayMS < 0 || a.DelayMS > 300000 {
		return nil, &worker.AgentError{Code: "invalid_config", Message: "delay_ms must be between 0 and 300000"}
	}
	return a, nil
}

func (a echoAgent) Execute(ctx context.Context, input json.RawMessage, e *worker.Execution) (json.RawMessage, error) {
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

type researchConfig struct {
	DelayMS int `json:"delay_ms"`
}

type researchAgent struct {
	cfg                researchConfig
	provider           as.ModelExecutor
	modelName          string
	allowDeterministic bool
}

func newResearchAgent(raw json.RawMessage, provider as.ModelExecutor, modelName string, allowDeterministic bool) (worker.Agent, error) {
	var cfg researchConfig
	if len(raw) > 0 && json.Unmarshal(raw, &cfg) != nil {
		return nil, &worker.AgentError{Code: "invalid_config", Message: "invalid research config"}
	}
	if cfg.DelayMS < 0 || cfg.DelayMS > 300000 {
		return nil, &worker.AgentError{Code: "invalid_config", Message: "delay_ms must be between 0 and 300000"}
	}
	if provider == nil && !allowDeterministic {
		return nil, &worker.AgentError{
			Code:    "model_provider_unconfigured",
			Message: "DEEPSEEK_API_KEY is required for research agent execution",
		}
	}
	return researchAgent{
		cfg:                cfg,
		provider:           provider,
		modelName:          modelName,
		allowDeterministic: allowDeterministic,
	}, nil
}

var researchKB = map[string]string{
	"agentscope": "AgentScope is a Go Agent SDK and persistent Runtime with Recording/Replay, Checkpoint recovery, Effect Journal, Outbox SSE delivery, and OpenTelemetry instrumentation.",
	"checkpoint": "AgentScope checkpoints persist normalized non-null JSON state with SHA-256 digests and monotonically increasing task sequences, pinned per Attempt start.",
	"outbox":     "AgentScope outbox delivers task events strictly in per-task sequence order using claim_token protection and exponential backoff up to 300s.",
}

func researchToolDef() as.ToolDefinition {
	return as.ToolDefinition{
		Name:        "lookup_docs",
		Description: "Look up verified read-only documentation notes by topic keyword (agentscope, checkpoint, outbox).",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"topic":{"type":"string"}},"required":["topic"]}`),
	}
}

func executeLookupDocs(_ context.Context, req as.ToolCallRequest) (as.ToolResult, error) {
	var args struct {
		Topic string `json:"topic"`
	}
	if err := json.Unmarshal(req.Arguments, &args); err != nil {
		return as.ToolResult{Error: &as.ToolError{Code: "invalid_args", Message: "topic is required"}}, nil
	}
	key := strings.ToLower(strings.TrimSpace(args.Topic))
	note, ok := researchKB[key]
	if !ok {
		note = researchKB["agentscope"]
	}
	out, _ := json.Marshal(map[string]string{"topic": key, "note": note})
	return as.ToolResult{Output: out}, nil
}

// Execute runs ModelCall -> ToolCall -> Effect Record -> Checkpoint Save -> optional delay (for takeover demo)
// -> Resume / Effect Lookup -> Final ModelCall synthesis, recording every call on the bound Worker Run.
func (a researchAgent) Execute(ctx context.Context, input json.RawMessage, e *worker.Execution) (json.RawMessage, error) {
	var reqInput struct {
		Question string `json:"question"`
		Topic    string `json:"topic"`
	}
	_ = json.Unmarshal(input, &reqInput)
	question := strings.TrimSpace(reqInput.Question)
	if question == "" {
		question = "Summarize how AgentScope handles durable recovery and event delivery."
	}
	topic := strings.ToLower(strings.TrimSpace(reqInput.Topic))
	if topic == "" {
		topic = "agentscope"
	}

	type savedState struct {
		Question string `json:"question"`
		Topic    string `json:"topic"`
		Notes    string `json:"notes"`
	}
	var st savedState
	if cp := e.Checkpoint().Resume(); cp != nil {
		if err := json.Unmarshal(cp.State, &st); err != nil {
			return nil, err
		}
	}

	effectKey := "research:docs:" + topic
	// A saved checkpoint must agree with the durable lookup. On takeover
	// verify the journal before synthesizing, without repeating the tool.
	if cached, ok, err := e.Effects().Lookup(ctx, effectKey); err != nil {
		return nil, err
	} else if ok {
		var found struct {
			Note string `json:"note"`
		}
		if json.Unmarshal(cached, &found) != nil || found.Note == "" ||
			(st.Notes != "" && (st.Notes != found.Note || st.Topic != topic || st.Question != question)) {
			return nil, errors.New("research checkpoint and effect disagree")
		}
		st = savedState{Question: question, Topic: topic, Notes: found.Note}
	} else if st.Notes != "" {
		return nil, errors.New("research checkpoint has no matching effect")
	}

	if st.Notes == "" {
		planReq := as.ModelRequest{
			Model: a.modelName,
			Messages: []as.Message{
				{Role: as.RoleSystem, Content: "You are a concise research assistant. Call lookup_docs first to gather facts before answering."},
				{Role: as.RoleUser, Content: question + " (topic: " + topic + ")"},
			},
			Tools:      []as.ToolDefinition{researchToolDef()},
			Parameters: as.ModelParameters{ToolChoice: as.ToolChoiceRequired},
		}
		planExec := a.provider
		if planExec == nil {
			args, _ := json.Marshal(map[string]string{"topic": topic})
			planExec = as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
				return as.ModelResponse{
					Message: as.Message{
						Role:      as.RoleAssistant,
						ToolCalls: []as.ToolCall{{ID: "det-call-1", Name: "lookup_docs", Arguments: args}},
					},
					FinishReason: as.FinishReasonToolCall,
				}, nil
			})
		}
		resp, ref, err := e.ModelCall(ctx, planReq, planExec, as.ModelCallOptions{InvocationKey: "plan"})
		if err != nil {
			return nil, err
		}
		var notes string
		if len(resp.Message.ToolCalls) > 0 {
			tRes, err := e.ExecuteTool(ctx, ref, resp.Message.ToolCalls[0], as.ToolExecutorFunc(executeLookupDocs))
			if err != nil {
				return nil, err
			}
			var parsed struct {
				Note string `json:"note"`
			}
			if tRes.Result.Error != nil || json.Unmarshal(tRes.Result.Output, &parsed) != nil || parsed.Note == "" {
				return nil, errors.New("research lookup returned no usable result")
			}
			if err := e.Effects().Record(ctx, effectKey, tRes.Result.Output); err != nil {
				return nil, err
			}
			notes = parsed.Note
		} else {
			return nil, errors.New("research model omitted the required tool call")
		}
		st = savedState{Question: question, Topic: topic, Notes: notes}
		rawState, _ := json.Marshal(st)
		if _, err := e.Checkpoint().Save(ctx, rawState); err != nil {
			return nil, err
		}
		if a.cfg.DelayMS > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(a.cfg.DelayMS) * time.Millisecond):
			}
		}
	}

	synthReq := as.ModelRequest{
		Model: a.modelName,
		Messages: []as.Message{
			{Role: as.RoleSystem, Content: "Synthesize a concise factual answer strictly from the provided notes."},
			{Role: as.RoleUser, Content: "Question: " + st.Question + "\nNotes: " + st.Notes},
		},
	}
	synthExec := a.provider
	if synthExec == nil {
		synthExec = as.ModelExecutorFunc(func(context.Context, as.ModelRequest) (as.ModelResponse, error) {
			return as.ModelResponse{
				Message:      as.Message{Role: as.RoleAssistant, Content: st.Notes},
				FinishReason: as.FinishReasonStop,
			}, nil
		})
	}
	finalResp, _, err := e.ModelCall(ctx, synthReq, synthExec, as.ModelCallOptions{InvocationKey: "synthesize"})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{
		"question": st.Question,
		"topic":    st.Topic,
		"answer":   finalResp.Message.Content,
		"provider": func() string {
			if a.provider != nil {
				return "deepseek:" + a.modelName
			}
			return "deterministic-test"
		}(),
	})
}
