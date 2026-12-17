package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/demoagent"
	"github.com/resonaaaaa/AgentScope/internal/demotools"
	mysqlstorage "github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/provider/deepseek"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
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

	switch opts.mode {
	case modeLive:
		return runLive(ctx, opts, config, output)
	case modeRecord:
		return runRecord(ctx, opts, config, output)
	case modeReplay:
		db, err := openRecordingDB(ctx, config.mysqlDSN)
		if err != nil {
			return err
		}
		defer db.Close()
		store, err := mysqlstorage.NewRecorder(db)
		if err != nil {
			return err
		}
		return runReplay(ctx, store, opts, config.model, output)
	default:
		return fmt.Errorf("unsupported mode %q", opts.mode)
	}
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

func runLive(ctx context.Context, opts demoOptions, config demoConfig, output io.Writer) error {
	model, err := newDeepSeekModel(config)
	if err != nil {
		return err
	}
	registry := &agentscope.LegacyToolRegistry{}
	for _, tool := range demotools.ProductTools() {
		if err := registry.Register(tool); err != nil {
			return fmt.Errorf("register tool %q: %w", tool.Definition.Name, err)
		}
	}
	agentConfig, _, _, err := buildDemoAgentConfig(config.model)
	if err != nil {
		return err
	}
	answer, err := executeDemoAgent(model, registry, agentConfig, opts.input)(ctx)
	if err != nil {
		return fmt.Errorf("run agent: %w", err)
	}
	if _, err := fmt.Fprintln(output, answer.Content); err != nil {
		return fmt.Errorf("write answer: %w", err)
	}
	return nil
}

func runRecord(ctx context.Context, opts demoOptions, config demoConfig, output io.Writer) error {
	model, err := newDeepSeekModel(config)
	if err != nil {
		return err
	}
	db, err := openRecordingDB(ctx, config.mysqlDSN)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := mysqlstorage.MigrateUp(ctx, config.mysqlDSN); err != nil {
		return fmt.Errorf("migrate MySQL recorder: %w", err)
	}

	recorder, err := mysqlstorage.NewRecorder(db)
	if err != nil {
		return err
	}
	return recordDemo(ctx, recorder, model, opts, config.model, output)
}

func recordDemo(ctx context.Context, recorder recording.Recorder, model agentscope.Model, opts demoOptions, modelName string, output io.Writer) error {
	runID, err := newDemoRunID()
	if err != nil {
		return fmt.Errorf("create run ID: %w", err)
	}
	recordedModel, err := recording.NewRecordingModel(model, recorder, runID)
	if err != nil {
		return fmt.Errorf("record DeepSeek model: %w", err)
	}
	registry := &agentscope.LegacyToolRegistry{}
	for _, tool := range demotools.ProductTools() {
		wrapped, err := recording.NewRecordingToolExecutor(tool.Definition.Name, tool.Executor, recorder, runID)
		if err != nil {
			return fmt.Errorf("record tool %q: %w", tool.Definition.Name, err)
		}
		tool.Executor = wrapped
		if err := registry.Register(tool); err != nil {
			return fmt.Errorf("register tool %q: %w", tool.Definition.Name, err)
		}
	}
	agentConfig, _, configJSON, err := buildDemoAgentConfig(modelName)
	if err != nil {
		return err
	}
	run := recording.Run{
		ID: runID, AgentType: demoAgentType, AgentVersion: demoAgentVersion,
		Input: opts.input, Config: configJSON,
	}
	answer, err := recording.RecordRun(ctx, recorder, run, executeDemoAgent(recordedModel, registry, agentConfig, opts.input))
	if err != nil {
		var writeErr *recording.WriteError
		if !errors.As(err, &writeErr) || writeErr.Stage != "run_started" {
			if _, outErr := fmt.Fprintf(output, "Run ID: %s\n", runID); outErr != nil {
				return errors.Join(fmt.Errorf("run agent (run %s): %w", runID, err), fmt.Errorf("write run ID: %w", outErr))
			}
		}
		return fmt.Errorf("run agent (run %s): %w", runID, err)
	}
	if _, err := fmt.Fprintf(output, "%s\nRun ID: %s\n", answer.Content, runID); err != nil {
		return fmt.Errorf("write answer: %w", err)
	}
	return nil
}

func runReplay(ctx context.Context, reader replay.SnapshotReader, opts demoOptions, modelName string, output io.Writer) error {
	if reader == nil {
		return errors.New("replay snapshot reader is nil")
	}
	if strings.TrimSpace(opts.runID) == "" || strings.TrimSpace(opts.runID) != opts.runID {
		return errors.New("-run-id is required in replay mode without surrounding whitespace")
	}
	runID := opts.runID
	session, err := replay.OpenSession(ctx, reader, runID)
	if err != nil {
		return fmt.Errorf("open replay session: %w", err)
	}

	input := opts.input
	if !opts.hasInput {
		input = session.Run().Input
	}

	replayModel, err := replay.NewReplayModel(session)
	if err != nil {
		return fmt.Errorf("create replay model: %w", err)
	}
	registry := &agentscope.LegacyToolRegistry{}
	for _, tool := range demotools.ProductTools() {
		replayTool, err := replay.NewReplayToolExecutor(tool.Definition.Name, session)
		if err != nil {
			return fmt.Errorf("create replay tool %q: %w", tool.Definition.Name, err)
		}
		tool.Executor = replayTool
		if err := registry.Register(tool); err != nil {
			return fmt.Errorf("register tool %q: %w", tool.Definition.Name, err)
		}
	}

	agentConfig, currentSnapshot, _, err := buildDemoAgentConfig(modelName)
	if err != nil {
		return err
	}
	compareConfig := func(recordedRaw json.RawMessage) error {
		var recorded demoAgentSnapshot
		decoder := json.NewDecoder(bytes.NewReader(recordedRaw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&recorded); err != nil {
			return fmt.Errorf("decode recorded config: %w", err)
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			return errors.New("recorded config has trailing JSON")
		}
		if !reflect.DeepEqual(recorded, currentSnapshot) {
			return fmt.Errorf("recorded config (model=%q, max_model_call=%d) differs from current config (model=%q, max_model_call=%d)",
				recorded.ModelName, recorded.MaxModelCall, currentSnapshot.ModelName, currentSnapshot.MaxModelCall)
		}
		return nil
	}

	result, err := replay.ReplayRun(ctx, session, input, compareConfig, executeDemoAgent(replayModel, registry, agentConfig, input))
	if err != nil {
		return fmt.Errorf("replay agent: %w", err)
	}
	if result.AgentErr != nil {
		if _, err := fmt.Fprintf(output, "Replayed historical failure: %v\nRun ID: %s\n", result.AgentErr, runID); err != nil {
			return fmt.Errorf("write replay result: %w", err)
		}
		return nil
	}
	if _, err := fmt.Fprintf(output, "%s\nRun ID: %s\n", result.Output.Content, runID); err != nil {
		return fmt.Errorf("write answer: %w", err)
	}
	return nil
}

func newDeepSeekModel(config demoConfig) (agentscope.Model, error) {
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

func executeDemoAgent(model agentscope.Model, registry *agentscope.LegacyToolRegistry, config demoagent.AgentConfig, input string) func(context.Context) (agentscope.Message, error) {
	agent := demoagent.NewAgent(model, registry, config)
	return func(ctx context.Context) (agentscope.Message, error) {
		answer, err := agent.Run(ctx, input)
		if err == nil && strings.TrimSpace(answer.Content) == "" {
			return agentscope.Message{}, errors.New("agent returned an empty answer")
		}
		return answer, err
	}
}

func newDemoRunID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return "run-" + hex.EncodeToString(value[:]), nil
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
