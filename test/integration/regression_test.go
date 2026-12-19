// Tests controlled TLS recording, helper and CLI parity, and explicitly gated live evaluation.
package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/agentscopetest"
	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/internal/demoagent"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

const stockRules = `{"schema_version":"1.0.0","rules":[
 {"id":"status","type":"run.status","expected":"succeeded"},
 {"id":"one-lookup","type":"tool.count","tool":"lookup","min":1,"max":1},
 {"id":"lookup-id","type":"tool.arguments","tool":"lookup","path":"/id","expected":1},
 {"id":"available","type":"output.json","path":"/available","expected":true}
 ]}`

func stockFixture(t *testing.T, modelName string) (agentscopetest.RecordOptions, agentscopetest.ExecuteAgent) {
	t.Helper()
	cfg := demoagent.AgentConfig{ModelName: modelName, MaxModelCall: 2, Timeout: 25 * time.Second,
		Parameters:   agentscope.ModelParameters{ToolChoice: agentscope.ToolChoiceAuto, MaxTokens: new(256)},
		SystemPrompt: `Call lookup once with integer id 1. Then return only the JSON object {"available":true} from the tool result without Markdown.`}
	rules, err := evaluate.ParseConfig([]byte(stockRules))
	if err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tool := agentscope.RegisteredTool{
		Definition: agentscope.ToolDefinition{Name: "lookup", Description: "Check stock by ID.",
			Parameters: json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"],"additionalProperties":false}`)},
		Executor: toolFunc(func(context.Context, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"available":true}`), nil
		}),
	}
	return agentscopetest.RecordOptions{Run: recording.Run{AgentType: "stock-regression", AgentVersion: "v1", Input: "Check stock for ID 1.", Config: config}, Rules: &rules,
		Tools: []agentscope.RegisteredTool{tool}}, func(ctx context.Context, input string, model agentscope.Model, tools *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
		return demoagent.NewAgent(model, tools, cfg).Run(ctx, input)
	}
}

func stockProvider(t *testing.T, id int) agentscope.Model {
	t.Helper()
	var count atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var incoming struct {
			Messages []agentscope.Message `json:"messages"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer "+fixtureAPIKey || json.NewDecoder(r.Body).Decode(&incoming) != nil {
			http.Error(w, "invalid synthetic request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch count.Add(1) {
		case 1:
			if len(incoming.Messages) != 2 || incoming.Messages[1].Role != agentscope.RoleUser {
				t.Error("first request did not carry the prompt")
			}
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"lookup-request","type":"function","function":{"name":"lookup","arguments":"{\"id\":%d}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":8,"completion_tokens":4,"total_tokens":12}}`, id)
		case 2:
			if len(incoming.Messages) != 4 || incoming.Messages[3].Role != agentscope.RoleTool ||
				incoming.Messages[3].ToolCallID != "lookup-request" || incoming.Messages[3].Content != `{"available":true}` {
				t.Error("second request did not carry the tool result")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"{\"available\":true}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":6,"total_tokens":16}}`)
		default:
			t.Error("unexpected model request")
			http.Error(w, "unexpected request", http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		if count.Load() != 2 {
			t.Errorf("expected two synthetic model requests, got %d", count.Load())
		}
	})
	return newProvider(t, fixtureAPIKey, srv.URL, srv.Client())
}

func TestControlledProviderRegression(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	opts, execute := stockFixture(t, "fixture")
	opts.Model = stockProvider(t, 1)
	pass, base, err := agentscopetest.RecordCase(ctx, opts, execute)
	agentscopetest.RequirePass(t, pass, err)
	opts.Baseline = func(context.Context) (regression.Resolution, error) {
		return regression.Resolution{Snapshot: base}, nil
	}
	opts.Model = stockProvider(t, 2)
	fail, changed, err := agentscopetest.RecordCase(ctx, opts, execute)
	if err != nil || fail.Status != regression.Failed || fail.Diff == nil || fail.Diff.FirstDivergence == nil ||
		fail.Diff.FirstDivergence.StepIndex == nil || *fail.Diff.FirstDivergence.StepIndex != 0 {
		t.Fatalf("failed candidate regression: %+v %v", fail, err)
	}
	issue := fail.Evaluation.Results[2].Issues
	if len(issue) != 1 || issue[0].Location.StartedSequence != 4 || issue[0].Location.Path != "tool_input/id" {
		t.Fatal(issue)
	}
	withoutDiff := regression.EvaluateCase(ctx, "candidate", regression.Resolution{Snapshot: changed}, opts.Rules, nil)
	if !reflect.DeepEqual(withoutDiff.Evaluation, fail.Evaluation) {
		t.Fatal("diff affected evaluation")
	}

	dir := t.TempDir()
	for name, snap := range map[string]recording.Snapshot{"baseline.json": base, "candidate.json": changed} {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		writeErr := snapshotfile.WriteReplaySnapshot(f, snap, fixtureAPIKey)
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			t.Fatal(writeErr, closeErr)
		}
	}
	config := fmt.Sprintf(`{"schema_version":"1.0.0","rule_sets":[{"id":"stock","config":%s}],"cases":[{"id":"candidate","rule_set":"stock","baseline":{"kind":"snapshot","path":"baseline.json"},"candidate":{"kind":"snapshot","path":"candidate.json"}}]}`, stockRules)
	suitePath := filepath.Join(dir, "suite.json")
	if err := os.WriteFile(suitePath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "agentscope.exe")
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", exe, "./cmd/agentscope")
	build.Dir = "../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	cmd := exec.CommandContext(ctx, exe, "test", "--suite", suitePath, "--json")
	output, err := cmd.Output()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("unexpected CLI failure: %v", err)
	}
	var report regression.SuiteResult
	if err := json.Unmarshal(output, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Cases) != 1 || report.Cases[0].Status != fail.Status || !reflect.DeepEqual(report.Cases[0].Evaluation, fail.Evaluation) ||
		report.Cases[0].Diff == nil || !reflect.DeepEqual(report.Cases[0].Diff.FirstDivergence, fail.Diff.FirstDivergence) {
		t.Fatal("Go and CLI findings differ")
	}
	opts.Model = stockProvider(t, 1)
	fixed, _, err := agentscopetest.RecordCase(ctx, opts, execute)
	agentscopetest.RequirePass(t, fixed, err)
}

func TestLiveProviderRegression(t *testing.T) {
	if os.Getenv("AGENTSCOPE_LIVE_E2E") != "1" {
		t.Skip("set AGENTSCOPE_LIVE_E2E=1 for the live provider regression")
	}
	key, model := os.Getenv("DEEPSEEK_API_KEY"), os.Getenv("DEEPSEEK_MODEL")
	if strings.TrimSpace(key) == "" || strings.TrimSpace(model) == "" {
		t.Fatal("live regression requires DEEPSEEK_API_KEY and DEEPSEEK_MODEL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)
	opts, execute := stockFixture(t, model)
	opts.Model = newProvider(t, key, os.Getenv("DEEPSEEK_BASE_URL"), &http.Client{Transport: transport, Timeout: 15 * time.Second})
	result, _, err := agentscopetest.RecordCase(ctx, opts, execute, key)
	data, encodeErr := json.Marshal(result)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	t.Logf("live regression %s", data)
	agentscopetest.RequirePass(t, result, err)
}
