// Test coverage:
// - CLI argument parsing for live, record, and replay modes.
// - .env fallback, environment precedence, per-mode configuration validation, and safe parse errors.
// - Database DSN validation, run ID generation, and end-to-end replay assembly with InMemoryRecorder.
package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/demotools"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
)

func TestParseDemoArgs(t *testing.T) {
	t.Run("defaults to record mode with default input", func(t *testing.T) {
		opts, err := parseDemoArgs(nil)
		if err != nil {
			t.Fatalf("parseDemoArgs: %v", err)
		}
		if opts.mode != modeRecord || opts.runID != "" || opts.input != defaultDemoInput || opts.hasInput {
			t.Fatalf("unexpected default opts: %+v", opts)
		}
	})

	t.Run("live mode with positional input", func(t *testing.T) {
		opts, err := parseDemoArgs([]string{"-mode", "live", "查询", "P1002"})
		if err != nil {
			t.Fatalf("parseDemoArgs: %v", err)
		}
		if opts.mode != modeLive || opts.input != "查询 P1002" || !opts.hasInput {
			t.Fatalf("unexpected live opts: %+v", opts)
		}
	})

	t.Run("replay mode with run ID and no input", func(t *testing.T) {
		opts, err := parseDemoArgs([]string{"-mode=replay", "-run-id=run-123"})
		if err != nil {
			t.Fatalf("parseDemoArgs: %v", err)
		}
		if opts.mode != modeReplay || opts.runID != "run-123" || opts.input != "" || opts.hasInput {
			t.Fatalf("unexpected replay opts: %+v", opts)
		}
	})

	t.Run("replay mode with run ID and explicit input", func(t *testing.T) {
		opts, err := parseDemoArgs([]string{"-mode=replay", "-run-id=run-123", "custom input"})
		if err != nil {
			t.Fatalf("parseDemoArgs: %v", err)
		}
		if opts.mode != modeReplay || opts.runID != "run-123" || opts.input != "custom input" || !opts.hasInput {
			t.Fatalf("unexpected replay opts: %+v", opts)
		}
	})

	for _, tt := range []struct {
		name string
		args []string
	}{
		{name: "unsupported mode", args: []string{"-mode=diff"}},
		{name: "run-id in live mode", args: []string{"-mode=live", "-run-id=run-1"}},
		{name: "run-id in record mode", args: []string{"-mode=record", "-run-id=run-1"}},
		{name: "missing run-id in replay mode", args: []string{"-mode=replay"}},
		{name: "empty run-id in replay mode", args: []string{"-mode=replay", "-run-id="}},
		{name: "whitespace run-id", args: []string{"-mode=replay", "-run-id= run-1"}},
		{name: "blank positional input", args: []string{"-mode=replay", "-run-id=run-1", "  ", "\t"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := parseDemoArgs(tt.args); err == nil {
				t.Fatalf("expected error for args %v", tt.args)
			}
		})
	}
}

func TestLoadDemoConfig(t *testing.T) {
	for _, tt := range []struct {
		name    string
		mode    demoMode
		env     map[string]string
		dotenv  string
		want    demoConfig
		wantErr string
	}{
		{
			name:   "file fills missing values without overriding environment",
			mode:   modeRecord,
			env:    map[string]string{"DEEPSEEK_MODEL": "env-model"},
			dotenv: "DEEPSEEK_API_KEY='file-key'\nDEEPSEEK_MODEL=file-model\nDEEPSEEK_BASE_URL=https://example.test\nAGENTSCOPE_MYSQL_DSN='user@tcp(localhost:3306)/app'\n",
			want:   demoConfig{apiKey: "file-key", model: "env-model", baseURL: "https://example.test", mysqlDSN: "user@tcp(localhost:3306)/app"},
		},
		{
			name: "missing file keeps defaults",
			mode: modeRecord,
			env:  map[string]string{"DEEPSEEK_API_KEY": "env-key", "AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			want: demoConfig{apiKey: "env-key", model: defaultDemoModel, mysqlDSN: "user@tcp(localhost:3306)/app"},
		},
		{
			name: "live mode does not require MySQL DSN",
			mode: modeLive,
			env:  map[string]string{"DEEPSEEK_API_KEY": "env-key"},
			want: demoConfig{apiKey: "env-key", model: defaultDemoModel},
		},
		{
			name: "replay mode does not require API key",
			mode: modeReplay,
			env:  map[string]string{"AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			want: demoConfig{model: defaultDemoModel, mysqlDSN: "user@tcp(localhost:3306)/app"},
		},
		{
			name:    "replay mode requires MySQL DSN",
			mode:    modeReplay,
			env:     map[string]string{"DEEPSEEK_API_KEY": "env-key"},
			wantErr: "AGENTSCOPE_MYSQL_DSN must be set for replay",
		},
		{
			name:    "missing API key",
			mode:    modeRecord,
			env:     map[string]string{"AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			wantErr: "DEEPSEEK_API_KEY must be set without surrounding whitespace",
		},
		{
			name:    "blank API key",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": "  ", "AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			wantErr: "DEEPSEEK_API_KEY must be set without surrounding whitespace",
		},
		{
			name:    "empty environment value is not overridden by .env",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": "", "AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			dotenv:  "DEEPSEEK_API_KEY=file-key\n",
			wantErr: "DEEPSEEK_API_KEY must be set without surrounding whitespace",
		},
		{
			name:    "explicit empty model fails validation",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": "env-key", "DEEPSEEK_MODEL": "", "AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			wantErr: "DEEPSEEK_MODEL must be a non-empty name without surrounding whitespace",
		},
		{
			name:    "model with surrounding whitespace fails validation",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": "env-key", "DEEPSEEK_MODEL": " deepseek-flash ", "AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			wantErr: "DEEPSEEK_MODEL must be a non-empty name without surrounding whitespace",
		},
		{
			name:    "explicit empty base URL fails validation",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": "env-key", "DEEPSEEK_BASE_URL": "", "AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			wantErr: "DEEPSEEK_BASE_URL must be a non-empty HTTPS URL without surrounding whitespace",
		},
		{
			name:    "base URL with surrounding whitespace fails validation",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": "env-key", "DEEPSEEK_BASE_URL": " https://example.test ", "AGENTSCOPE_MYSQL_DSN": "user@tcp(localhost:3306)/app"},
			wantErr: "DEEPSEEK_BASE_URL must be a non-empty HTTPS URL without surrounding whitespace",
		},
		{
			name:    "missing MySQL DSN",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": "env-key"},
			wantErr: "AGENTSCOPE_MYSQL_DSN must be set for record",
		},
		{
			name:    "blank MySQL DSN",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": "env-key", "AGENTSCOPE_MYSQL_DSN": "  "},
			wantErr: "AGENTSCOPE_MYSQL_DSN must be set for record",
		},
		{
			name:    "invalid environment value still fails validation",
			mode:    modeRecord,
			env:     map[string]string{"DEEPSEEK_API_KEY": " env-key "},
			dotenv:  "DEEPSEEK_API_KEY=file-key\n",
			wantErr: "DEEPSEEK_API_KEY must be set without surrounding whitespace",
		},
		{
			name:    "malformed file reports a safe error",
			mode:    modeRecord,
			dotenv:  "DEEPSEEK_API_KEY='file-key\n",
			wantErr: "cannot load .env: check file permissions and syntax",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			for _, key := range []string{"DEEPSEEK_API_KEY", "DEEPSEEK_MODEL", "DEEPSEEK_BASE_URL", "AGENTSCOPE_MYSQL_DSN"} {
				value, exists := tt.env[key]
				t.Setenv(key, value)
				if !exists {
					if err := os.Unsetenv(key); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tt.dotenv != "" {
				if err := os.WriteFile(".env", []byte(tt.dotenv), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := loadDemoConfig(tt.mode)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v; want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("got %+v; want %+v", got, tt.want)
			}
			if _, fromEnv := tt.env["DEEPSEEK_API_KEY"]; !fromEnv {
				if _, set := os.LookupEnv("DEEPSEEK_API_KEY"); set {
					t.Fatal("file value modified the process environment")
				}
			}
		})
	}
}

type stubDemoModel struct {
	generate func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error)
}

func (m stubDemoModel) Generate(ctx context.Context, req agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	return m.generate(ctx, req)
}

type failingStartRecorder struct{}

func (failingStartRecorder) StartRun(context.Context, recording.Run) error {
	return errors.New("db unavailable")
}
func (failingStartRecorder) Append(context.Context, recording.ExecutionEvent) error { return nil }
func (failingStartRecorder) FinishRun(context.Context, string, *agentscope.Message, error) error {
	return nil
}

func TestRecordDemoOutputsRunIDOnFailure(t *testing.T) {
	ctx := context.Background()
	recorder := &recording.InMemoryRecorder{}
	model := stubDemoModel{generate: func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error) {
		return agentscope.ModelResponse{}, context.DeadlineExceeded
	}}

	var out bytes.Buffer
	err := recordDemo(ctx, recorder, model, demoOptions{mode: modeRecord, input: "查询 P1001"}, defaultDemoModel, &out)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	const prefix = "Run ID: "
	line := strings.TrimSpace(out.String())
	if !strings.HasPrefix(line, prefix) {
		t.Fatalf("expected Run ID output on failure, got %q", out.String())
	}
	runID := strings.TrimPrefix(line, prefix)
	if !strings.Contains(err.Error(), runID) {
		t.Fatalf("expected error %q to contain run ID %q", err.Error(), runID)
	}

	var replayOut bytes.Buffer
	if err := runReplay(ctx, recorder, demoOptions{mode: modeReplay, runID: runID}, defaultDemoModel, &replayOut); err != nil {
		t.Fatalf("failed recorded run should be replayable: %v", err)
	}
	if !strings.Contains(replayOut.String(), "Replayed historical failure:") || !strings.Contains(replayOut.String(), "Run ID: "+runID) {
		t.Fatalf("unexpected replay output for failed run: %q", replayOut.String())
	}

	var startFailOut bytes.Buffer
	err = recordDemo(ctx, failingStartRecorder{}, model, demoOptions{mode: modeRecord, input: "查询 P1001"}, defaultDemoModel, &startFailOut)
	if err == nil || startFailOut.Len() != 0 {
		t.Fatalf("expected no Run ID output when StartRun fails, out=%q err=%v", startFailOut.String(), err)
	}
}

func recordDemoFixture(t *testing.T, recorder *recording.InMemoryRecorder, runID, input string, failModel bool) {
	t.Helper()
	step := 0
	model := stubDemoModel{generate: func(_ context.Context, req agentscope.ModelRequest) (agentscope.ModelResponse, error) {
		if failModel {
			return agentscope.ModelResponse{}, context.DeadlineExceeded
		}
		step++
		switch step {
		case 1:
			return agentscope.ModelResponse{
				FinishReason: agentscope.FinishReasonToolCall,
				Message: agentscope.Message{
					Role: agentscope.RoleAssistant,
					ToolCalls: []agentscope.ToolCall{{
						ID: "call-1", Name: "get_product_info", Arguments: json.RawMessage(`{"product_id":"P1001"}`),
					}},
				},
			}, nil
		case 2:
			return agentscope.ModelResponse{
				FinishReason: agentscope.FinishReasonToolCall,
				Message: agentscope.Message{
					Role: agentscope.RoleAssistant,
					ToolCalls: []agentscope.ToolCall{{
						ID: "call-2", Name: "get_inventory", Arguments: json.RawMessage(`{"product_id":"P1001"}`),
					}},
				},
			}, nil
		default:
			return agentscope.ModelResponse{
				FinishReason: agentscope.FinishReasonStop,
				Message:      agentscope.Message{Role: agentscope.RoleAssistant, Content: "P1001 Mechanical Keyboard 79.99 USD 库存 42"},
			}, nil
		}
	}}
	recordedModel, err := recording.NewRecordingModel(model, recorder, runID)
	if err != nil {
		t.Fatal(err)
	}
	registry := &agentscope.LegacyToolRegistry{}
	for _, tool := range demotools.ProductTools() {
		wrapped, err := recording.NewRecordingToolExecutor(tool.Definition.Name, tool.Executor, recorder, runID)
		if err != nil {
			t.Fatal(err)
		}
		tool.Executor = wrapped
		if err := registry.Register(tool); err != nil {
			t.Fatal(err)
		}
	}
	agentConfig, _, configJSON, err := buildDemoAgentConfig(defaultDemoModel)
	if err != nil {
		t.Fatal(err)
	}
	run := recording.Run{
		ID: runID, AgentType: demoAgentType, AgentVersion: demoAgentVersion,
		Input: input, Config: configJSON,
	}
	_, err = recording.RecordRun(context.Background(), recorder, run, executeDemoAgent(recordedModel, registry, agentConfig, input))
	if !failModel && err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	if failModel && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
}

func TestRunReplay(t *testing.T) {
	ctx := context.Background()
	recorder := &recording.InMemoryRecorder{}
	recordDemoFixture(t, recorder, "run-older", "P1001 的价格是多少？", false)
	recordDemoFixture(t, recorder, "run-latest", "查询 P1001 完整信息", false)
	recordDemoFixture(t, recorder, "run-failed", "会超时的请求", true)

	t.Run("replays run using historical input when no input provided", func(t *testing.T) {
		var out bytes.Buffer
		err := runReplay(ctx, recorder, demoOptions{mode: modeReplay, runID: "run-latest"}, defaultDemoModel, &out)
		if err != nil {
			t.Fatalf("runReplay: %v", err)
		}
		if !strings.Contains(out.String(), "P1001 Mechanical Keyboard 79.99 USD 库存 42") || !strings.Contains(out.String(), "Run ID: run-latest") {
			t.Fatalf("unexpected replay output: %q", out.String())
		}
	})

	t.Run("replays specific older run ID without input", func(t *testing.T) {
		var out bytes.Buffer
		err := runReplay(ctx, recorder, demoOptions{mode: modeReplay, runID: "run-older"}, defaultDemoModel, &out)
		if err != nil {
			t.Fatalf("runReplay: %v", err)
		}
		if !strings.Contains(out.String(), "Run ID: run-older") {
			t.Fatalf("unexpected replay output: %q", out.String())
		}
	})

	t.Run("explicit mismatched input reports input mismatch", func(t *testing.T) {
		var out bytes.Buffer
		err := runReplay(ctx, recorder, demoOptions{mode: modeReplay, runID: "run-older", input: "different input", hasInput: true}, defaultDemoModel, &out)
		var replayErr *replay.ReplayError
		if !errors.As(err, &replayErr) || replayErr.Kind != replay.ErrKindInputMismatch {
			t.Fatalf("expected input mismatch, got %v", err)
		}
	})

	t.Run("mismatched model config reports config mismatch", func(t *testing.T) {
		var out bytes.Buffer
		err := runReplay(ctx, recorder, demoOptions{mode: modeReplay, runID: "run-older"}, "other-model", &out)
		var replayErr *replay.ReplayError
		if !errors.As(err, &replayErr) || replayErr.Kind != replay.ErrKindConfigMismatch {
			t.Fatalf("expected config mismatch, got %v", err)
		}
	})

	t.Run("replays complete historical failure with diagnostic output", func(t *testing.T) {
		var out bytes.Buffer
		err := runReplay(ctx, recorder, demoOptions{mode: modeReplay, runID: "run-failed"}, defaultDemoModel, &out)
		if err != nil {
			t.Fatalf("runReplay failed run: %v", err)
		}
		if !strings.Contains(out.String(), "Replayed historical failure:") || !strings.Contains(out.String(), "Run ID: run-failed") {
			t.Fatalf("unexpected failure replay output: %q", out.String())
		}
	})

	t.Run("requires run ID", func(t *testing.T) {
		var out bytes.Buffer
		err := runReplay(ctx, recorder, demoOptions{mode: modeReplay}, defaultDemoModel, &out)
		if err == nil || !strings.Contains(err.Error(), "-run-id is required") {
			t.Fatalf("expected missing run-id error, got %v", err)
		}
	})
}

func TestOpenRecordingDBValidation(t *testing.T) {
	for _, tt := range []struct {
		name    string
		dsn     string
		wantErr string
	}{
		{
			name:    "malformed DSN",
			dsn:     "not-a-valid-dsn",
			wantErr: "AGENTSCOPE_MYSQL_DSN must specify a valid MySQL connection and database",
		},
		{
			name:    "missing database name",
			dsn:     "user:secret-pass@tcp(127.0.0.1:3306)/",
			wantErr: "AGENTSCOPE_MYSQL_DSN must specify a valid MySQL connection and database",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, err := openRecordingDB(context.Background(), tt.dsn)
			if db != nil {
				db.Close()
				t.Fatal("expected nil db on invalid DSN")
			}
			if err == nil || err.Error() != tt.wantErr {
				t.Fatalf("err = %v; want %q", err, tt.wantErr)
			}
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	db, err := openRecordingDB(ctx, "user:secret-pass@tcp(127.0.0.1:3306)/app")
	if db != nil {
		db.Close()
		t.Fatal("expected nil db on canceled context")
	}
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "connect MySQL recorder:") {
		t.Fatalf("unexpected ping error: %v", err)
	}
	if strings.Contains(err.Error(), "secret-pass") {
		t.Fatalf("database password leaked in error: %v", err)
	}
}

func TestNewDemoRunID(t *testing.T) {
	first, err := newDemoRunID()
	if err != nil {
		t.Fatalf("newDemoRunID: %v", err)
	}
	second, err := newDemoRunID()
	if err != nil {
		t.Fatalf("newDemoRunID: %v", err)
	}
	if first == second {
		t.Fatalf("generated duplicate run ID %q", first)
	}
	if !strings.HasPrefix(first, "run-") || len(first) != 36 || strings.TrimSpace(first) != first {
		t.Fatalf("unexpected run ID format: %q", first)
	}
	decoded, err := hex.DecodeString(strings.TrimPrefix(first, "run-"))
	if err != nil || len(decoded) != 16 {
		t.Fatalf("run ID hex suffix invalid: %q, err=%v", first, err)
	}
}

func TestRunDemoRejectsBlankInput(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("DEEPSEEK_API_KEY", "env-key")
	t.Setenv("AGENTSCOPE_MYSQL_DSN", "user@tcp(127.0.0.1:3306)/app")

	var out bytes.Buffer
	err := runDemo(context.Background(), []string{"  ", "\t"}, &out)
	if err == nil || err.Error() != "user input is empty" {
		t.Fatalf("err = %v; want %q", err, "user input is empty")
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected output written: %q", out.String())
	}
}
