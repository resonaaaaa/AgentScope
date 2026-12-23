package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/demoagent"
	"github.com/resonaaaaa/AgentScope/internal/demotools"
	"github.com/resonaaaaa/AgentScope/provider/deepseek"
	mysqlstorage "github.com/resonaaaaa/AgentScope/storage/mysql"
)

const (
	defaultDemoModel = "deepseek-flash"
	defaultDemoInput = "请查询商品 P1001 的名称、价格、币种和可用库存。"
	demoAgentType    = "demo-agent"
	demoAgentVersion = "v1"
	demoSystemPrompt = "你是商品信息助手。查询商品时，使用 get_product_info 获取名称和价格，" +
		"使用 get_inventory 获取可用库存。每次模型响应最多调用一个工具，" +
		"如需两个工具，请分轮依次调用。仅根据工具结果回答，明确写出商品 ID、名称、价格、币种和可用库存；不要编造缺失信息。"
)

type demoMode string

const (
	modeLive   demoMode = "live"
	modeRecord demoMode = "record"
	modeReplay demoMode = "replay"
)

type demoOptions struct {
	mode     demoMode
	runID    string
	input    string
	hasInput bool
}

type demoConfig struct {
	apiKey   string
	model    string
	baseURL  string
	mysqlDSN string
}

type demoAgentSnapshot struct {
	AgentType    string                     `json:"agent_type"`
	AgentVersion string                     `json:"agent_version"`
	ModelName    string                     `json:"model_name"`
	MaxModelCall int                        `json:"max_model_call"`
	TimeoutMS    int64                      `json:"timeout_ms"`
	SystemPrompt string                     `json:"system_prompt"`
	Parameters   agentscope.ModelParameters `json:"parameters"`
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	if err := runDemo(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
}

func runDemo(ctx context.Context, args []string, output io.Writer) error {
	opts, err := parseDemoArgs(args)
	if err != nil {
		return err
	}
	config, err := loadDemoConfig(opts.mode)
	if err != nil {
		return err
	}

	var cfg = agentscope.ScopeConfig{Mode: agentscope.Mode(opts.mode)}
	var model agentscope.ModelExecutor
	if opts.mode != modeReplay {
		model, err = newDeepSeekModel(config)
		if err != nil {
			return err
		}
	}
	if opts.mode != modeLive {
		if opts.mode == modeRecord {
			if err = mysqlstorage.MigrateUp(ctx, config.mysqlDSN); err != nil {
				return err
			}
		}
		db, err := openRecordingDB(ctx, config.mysqlDSN)
		if err != nil {
			return err
		}
		defer db.Close()
		store, err := mysqlstorage.New(db)
		if err != nil {
			return err
		}
		defer store.Close()
		cfg.Recorder = store
		cfg.SnapshotReader = store
	}
	return execute(ctx, cfg, model, opts, config.model, output)
}
func parseDemoArgs(args []string) (demoOptions, error) {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	modeFlag := fs.String("mode", string(modeRecord), "execution mode: live, record, or replay")
	runIDFlag := fs.String("run-id", "", "recorded run ID to replay")
	if err := fs.Parse(args); err != nil {
		return demoOptions{}, err
	}

	mode := demoMode(*modeFlag)
	switch mode {
	case modeLive, modeRecord, modeReplay:
	default:
		return demoOptions{}, fmt.Errorf("unsupported mode %q: expected live, record, or replay", *modeFlag)
	}

	runID := *runIDFlag
	if mode == modeReplay {
		if strings.TrimSpace(runID) == "" || strings.TrimSpace(runID) != runID {
			return demoOptions{}, errors.New("-run-id is required in replay mode without surrounding whitespace")
		}
	} else if runID != "" {
		return demoOptions{}, errors.New("-run-id is only supported in replay mode")
	}

	opts := demoOptions{mode: mode, runID: runID}
	if pos := fs.Args(); len(pos) > 0 {
		input := strings.Join(pos, " ")
		if strings.TrimSpace(input) == "" {
			return demoOptions{}, errors.New("user input is empty")
		}
		opts.input = input
		opts.hasInput = true
	} else if mode != modeReplay {
		opts.input = defaultDemoInput
	}
	return opts, nil
}

func execute(ctx context.Context, cfg agentscope.ScopeConfig, model agentscope.ModelExecutor, opts demoOptions, modelName string, out io.Writer) error {
	registry := agentscope.NewToolRegistry()
	for _, tool := range demotools.ProductTools() {
		if err := registry.Register(tool.Definition, tool.Executor); err != nil {
			return err
		}
	}
	cfg.ToolRegistry = registry
	scope, err := agentscope.NewScope(cfg)
	if err != nil {
		return err
	}
	defer scope.Close()
	if cfg.Mode == agentscope.ModeReplay && !opts.hasInput {
		events, err := cfg.SnapshotReader.Snapshot(ctx, opts.runID)
		if err != nil {
			return err
		}
		v, err := agentscope.ReadEvents(opts.runID, events)
		if err != nil {
			return err
		}
		in := v[0].Options.Input
		if in == nil || in.Type != "text" || json.Unmarshal(in.Data, &opts.input) != nil {
			return agentscope.ErrInsufficientEvidence
		}
	}
	config, _, raw, err := buildDemoAgentConfig(modelName)
	if err != nil {
		return err
	}
	run, err := scope.StartRun(ctx, agentscope.RunOptions{ReplaySourceRunID: opts.runID, StrictReplay: cfg.Mode == agentscope.ModeReplay, Input: agentscope.TextEvidence(opts.input), AgentType: demoAgentType, AgentVersion: demoAgentVersion, Config: raw})
	if err != nil {
		return err
	}
	answer, execErr := demoagent.NewAgent(run, model, scope.ToolRegistry(), config).Run(ctx, opts.input)
	result := agentscope.RunOutcome{Status: agentscope.RunStatusSucceeded, Output: agentscope.MessageEvidence(answer)}
	if execErr != nil {
		code := "execution"
		if errors.Is(execErr, context.DeadlineExceeded) {
			code = "timeout"
		} else if errors.Is(execErr, context.Canceled) {
			code = "cancelled"
		}
		result = agentscope.RunOutcome{Status: agentscope.RunStatusFailed, Error: &agentscope.RunError{Kind: "agent", Code: code, Message: "demo execution failed"}}
	}
	finishErr := run.Finish(ctx, result)
	if cfg.Mode == agentscope.ModeRecord {
		if _, err := fmt.Fprintln(out, "Run ID:", run.ID()); err != nil {
			return errors.Join(execErr, finishErr, err)
		}
	}
	if finishErr != nil {
		return errors.Join(execErr, finishErr)
	}
	if execErr != nil {
		if cfg.Mode == agentscope.ModeReplay && run.FirstDivergence() == nil {
			_, err = fmt.Fprintln(out, "Replayed failure:", result.Error.Code)
			return err
		}
		return fmt.Errorf("run %s: %w", run.ID(), execErr)
	}
	_, err = fmt.Fprintln(out, answer.Content)
	return err
}
func newDeepSeekModel(config demoConfig) (agentscope.ModelExecutor, error) {
	client, err := deepseek.NewClient(config.apiKey, config.baseURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create DeepSeek client: %w", err)
	}
	model, err := deepseek.NewAdapter(client)
	if err != nil {
		return nil, fmt.Errorf("create DeepSeek adapter: %w", err)
	}
	return model, nil
}

func buildDemoAgentConfig(modelName string) (demoagent.AgentConfig, demoAgentSnapshot, []byte, error) {
	agentConfig := demoagent.AgentConfig{
		MaxModelCall: 6,
		Timeout:      90 * time.Second,
		ModelName:    modelName,
		Parameters: agentscope.ModelParameters{
			ToolChoice: agentscope.ToolChoiceAuto,
		},
		SystemPrompt: demoSystemPrompt,
	}
	snapshot := demoAgentSnapshot{
		AgentType:    demoAgentType,
		AgentVersion: demoAgentVersion,
		ModelName:    agentConfig.ModelName,
		MaxModelCall: agentConfig.MaxModelCall,
		TimeoutMS:    agentConfig.Timeout.Milliseconds(),
		SystemPrompt: agentConfig.SystemPrompt,
		Parameters:   agentConfig.Parameters,
	}
	configJSON, err := json.Marshal(snapshot)
	if err != nil {
		return demoagent.AgentConfig{}, demoAgentSnapshot{}, nil, fmt.Errorf("encode agent config: %w", err)
	}
	return agentConfig, snapshot, configJSON, nil
}

func loadDemoConfig(mode demoMode) (demoConfig, error) {
	needAPIKey := mode != modeReplay
	needDSN := mode != modeLive

	apiKey, hasAPIKey := os.LookupEnv("DEEPSEEK_API_KEY")
	model, hasModel := os.LookupEnv("DEEPSEEK_MODEL")
	baseURL, hasBaseURL := os.LookupEnv("DEEPSEEK_BASE_URL")
	dsn, hasDSN := os.LookupEnv("AGENTSCOPE_MYSQL_DSN")
	// If any relevant environment variables are missing, attempt to load them from a .env file.
	if (needAPIKey && (!hasAPIKey || !hasBaseURL)) || !hasModel || (needDSN && !hasDSN) {
		fileEnv, err := godotenv.Read(".env")
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			// Parser errors can include text from the file.
			return demoConfig{}, errors.New("cannot load .env: check file permissions and syntax")
		}
		if needAPIKey && !hasAPIKey {
			apiKey, hasAPIKey = fileEnv["DEEPSEEK_API_KEY"]
		}
		if !hasModel {
			model, hasModel = fileEnv["DEEPSEEK_MODEL"]
		}
		if needAPIKey && !hasBaseURL {
			baseURL, hasBaseURL = fileEnv["DEEPSEEK_BASE_URL"]
		}
		if needDSN && !hasDSN {
			dsn = fileEnv["AGENTSCOPE_MYSQL_DSN"]
		}
	}
	if needAPIKey && (!hasAPIKey || strings.TrimSpace(apiKey) == "" || strings.TrimSpace(apiKey) != apiKey) {
		return demoConfig{}, errors.New("DEEPSEEK_API_KEY must be set without surrounding whitespace")
	}
	if !hasModel {
		model = defaultDemoModel
	}
	if strings.TrimSpace(model) == "" || strings.TrimSpace(model) != model {
		return demoConfig{}, errors.New("DEEPSEEK_MODEL must be a non-empty name without surrounding whitespace")
	}
	if needAPIKey && hasBaseURL && (strings.TrimSpace(baseURL) == "" || strings.TrimSpace(baseURL) != baseURL) {
		return demoConfig{}, errors.New("DEEPSEEK_BASE_URL must be a non-empty HTTPS URL without surrounding whitespace")
	}
	if needDSN && strings.TrimSpace(dsn) == "" {
		return demoConfig{}, errors.New("AGENTSCOPE_MYSQL_DSN must be set for " + string(mode))
	}
	return demoConfig{apiKey: apiKey, model: model, baseURL: baseURL, mysqlDSN: dsn}, nil
}

func openRecordingDB(ctx context.Context, dsn string) (*sql.DB, error) {
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil || config.DBName == "" {
		return nil, errors.New("AGENTSCOPE_MYSQL_DSN must specify a valid MySQL connection and database")
	}
	config.ParseTime = true
	if config.Timeout == 0 {
		config.Timeout = 5 * time.Second
	}
	if config.ReadTimeout == 0 {
		config.ReadTimeout = 10 * time.Second
	}
	if config.WriteTimeout == 0 {
		config.WriteTimeout = 10 * time.Second
	}
	connector, err := mysqldriver.NewConnector(config)
	if err != nil {
		return nil, errors.New("cannot configure MySQL recording connection")
	}
	db := sql.OpenDB(connector)
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connect MySQL recorder: %w", err)
	}
	return db, nil
}
