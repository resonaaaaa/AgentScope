// Test coverage:
// - CLI argument parsing for live, record, and replay modes.
// - .env fallback, environment precedence, per-mode configuration validation, and safe parse errors.
// - Database DSN validation, run ID generation, and end-to-end replay assembly with InMemoryRecorder.
package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/storage/memory"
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

func TestRoundTrip(t *testing.T) {
	for _, tool := range []bool{false, true} {
		store := memory.New()
		calls := 0
		model := agentscope.ModelExecutorFunc(func(ctx context.Context, req agentscope.ModelRequest) (agentscope.ModelResponse, error) {
			calls++
			m := agentscope.Message{Role: agentscope.RoleAssistant, Content: "done"}
			reason := agentscope.FinishReasonStop
			if tool && calls == 1 {
				m.ToolCalls = []agentscope.ToolCall{{ID: "t", Name: "get_inventory", Arguments: []byte(`{"product_id":"P1001"}`)}}
				reason = agentscope.FinishReasonToolCall
			}
			return agentscope.ModelResponse{Message: m, FinishReason: reason}, nil
		})
		var out bytes.Buffer
		if err := execute(t.Context(), agentscope.ScopeConfig{Mode: agentscope.ModeRecord, Recorder: store}, model, demoOptions{input: "hello"}, "m", &out); err != nil {
			t.Fatal(err)
		}
		id := strings.Fields(out.String())[2]
		events, err := store.Snapshot(t.Context(), id)
		want := 1
		if tool {
			want = 2
		}
		if err != nil || len(events) != 4*want {
			t.Fatal(err, len(events))
		}
		cfg := agentscope.ScopeConfig{Mode: agentscope.ModeReplay, SnapshotReader: store}
		out.Reset()
		if err := execute(t.Context(), cfg, model, demoOptions{runID: id}, "m", &out); err != nil || calls != want || out.String() != "done\n" {
			t.Fatal(err, calls, out.String())
		}
		for _, opt := range []demoOptions{{runID: id, hasInput: true, input: "wrong"}, {runID: id}} {
			name := "m"
			if !opt.hasInput {
				name = "wrong"
			}
			if err := execute(t.Context(), cfg, model, opt, name, &out); !errors.Is(err, agentscope.ErrReplayMismatch) {
				t.Fatal(err)
			}
		}
	}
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
