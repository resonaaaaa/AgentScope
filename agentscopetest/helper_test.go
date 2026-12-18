// Tests strict replay, first divergence, isolated recording, expected errors and Tripwire failures.
package agentscopetest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/agentscopetest"
	"github.com/resonaaaaa/AgentScope/evaluate"
	"github.com/resonaaaaa/AgentScope/internal/demoagent"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/regression"
	"github.com/resonaaaaa/AgentScope/replay"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

var cfg = demoagent.AgentConfig{ModelName: "fixture", SystemPrompt: "Use lookup and return JSON.", MaxModelCall: 2}
var lookup = agentscope.ToolDefinition{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}

const input = "Check stock."

func executeFor(config demoagent.AgentConfig) agentscopetest.ExecuteAgent {
	return func(ctx context.Context, input string, model agentscope.Model, tools *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
		return demoagent.NewAgent(model, tools, config).Run(ctx, input)
	}
}

func compareConfig(data json.RawMessage) error {
	var recorded demoagent.AgentConfig
	if err := json.Unmarshal(data, &recorded); err != nil {
		return err
	}
	want, _ := json.Marshal(cfg)
	got, _ := json.Marshal(recorded)
	if !bytes.Equal(want, got) {
		return errors.New("configuration differs")
	}
	return nil
}

func compileRules(t *testing.T, rules string) *evaluate.RuleSet {
	t.Helper()
	set, err := evaluate.ParseConfig([]byte(`{"schema_version":"1.0.0","rules":` + rules + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return &set
}

func TestStrictReplay(t *testing.T) {
	data, err := os.ReadFile("../testdata/regression/replay-stock.json")
	if err != nil {
		t.Fatal(err)
	}
	rules := compileRules(t, `[{"id":"usage","type":"budget.total_tokens","max":24}]`)
	run := func(execute agentscopetest.ExecuteAgent) (regression.CaseResult, error) {
		return agentscopetest.ReplayCase(t.Context(), bytes.NewReader(data), input, compareConfig, []agentscope.ToolDefinition{lookup}, rules, execute)
	}
	runOriginal := func() {
		r, err := run(executeFor(cfg))
		agentscopetest.RequirePass(t, r, err)
		if !r.Replay.Passed || r.Evidence != "replay_snapshot" || !r.Evaluation.Passed() {
			t.Fatal(r)
		}
	}
	runOriginal()
	changed := cfg
	changed.SystemPrompt = "Changed prompt"
	result, err := run(executeFor(changed))
	assertReplay(t, result, err, regression.Failed, replay.ErrKindRequestMismatch, 2)

	result, err = run(func(ctx context.Context, input string, model agentscope.Model, tools *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
		response, err := model.Generate(ctx, agentscope.ModelRequest{Model: cfg.ModelName, Messages: []agentscope.Message{{Role: agentscope.RoleSystem, Content: cfg.SystemPrompt}, {Role: agentscope.RoleUser, Content: input}}, Tools: tools.Definitions()})
		if err != nil {
			return agentscope.Message{}, err
		}
		_, err = tools.Execute(ctx, response.Message.ToolCalls[0].Name, json.RawMessage(`{"id":2}`))
		return agentscope.Message{}, err
	})
	assertReplay(t, result, err, regression.Failed, replay.ErrKindRequestMismatch, 4)
	if result.Replay.Field != "arguments" {
		t.Fatal(result.Replay)
	}

	result, err = run(func(context.Context, string, agentscope.Model, *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
		return agentscope.Message{Role: agentscope.RoleAssistant, Content: `{"available":true}`}, nil
	})
	assertReplay(t, result, err, regression.Failed, replay.ErrKindUnconsumedEvents, 2)
	result, err = run(func(ctx context.Context, input string, model agentscope.Model, tools *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
		msg, err := executeFor(cfg)(ctx, input, model, tools)
		if err != nil {
			return msg, err
		}
		_, err = model.Generate(ctx, agentscope.ModelRequest{})
		return msg, err
	})
	assertReplay(t, result, err, regression.Failed, replay.ErrKindUnexpectedCall, 8)
	runOriginal()
}

func assertReplay(t *testing.T, r regression.CaseResult, err error, status regression.Status, kind replay.ReplayErrorKind, sequence uint64) {
	t.Helper()
	var failure *replay.ReplayError
	if !errors.As(err, &failure) || r.Status != status || r.Replay == nil || r.Replay.Kind != kind || r.Replay.Sequence != sequence || r.Evaluation != nil {
		t.Fatalf("status=%s replay=%+v err=%v", r.Status, r.Replay, err)
	}
}

func TestReplayGuardsAndRejectedSources(t *testing.T) {
	data, err := os.ReadFile("../testdata/regression/replay-stock.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		execute agentscopetest.ExecuteAgent
	}{
		{"http", func(ctx context.Context, _ string, _ agentscope.Model, _ *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
			client := &http.Client{Transport: &replay.TripwireRoundTripper{Target: "guarded"}}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://fixture.invalid", nil)
			if err != nil {
				return agentscope.Message{}, err
			}
			response, err := client.Do(req)
			if response != nil {
				response.Body.Close()
				t.Error("unexpected live response")
			}
			return agentscope.Message{}, err
		}},
		{"tool", func(ctx context.Context, _ string, _ agentscope.Model, _ *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
			result, err := (&replay.TripwireToolExecutor{Name: "guarded"}).Execute(ctx, json.RawMessage("{}"))
			if result != nil {
				t.Error("unexpected tool output")
			}
			return agentscope.Message{}, err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := agentscopetest.ReplayCase(t.Context(), bytes.NewReader(data), input, compareConfig, []agentscope.ToolDefinition{lookup}, nil, tc.execute)
			assertReplay(t, r, err, regression.Error, replay.ErrKindTripwire, 0)
		})
	}
	loaded, err := (snapshotfile.Loader{}).Load(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var diagnostic bytes.Buffer
	if err := snapshotfile.WriteDiagnosticExport(&diagnostic, loaded.Snapshot, snapshotfile.DiagnosticOptions{}); err != nil {
		t.Fatal(err)
	}
	loaded.Snapshot.Run.FinishedAt = nil
	loaded.Snapshot.Run.Output = nil
	loaded.Snapshot.Run.Status = recording.RunRunning
	loaded.Snapshot.Run.RecordingStatus = recording.RecordingFailed
	loaded.Snapshot.Events = loaded.Snapshot.Events[:len(loaded.Snapshot.Events)-1]
	loaded.Snapshot.Run.LastSequence--
	var incomplete bytes.Buffer
	if err := snapshotfile.WriteReplaySnapshot(&incomplete, loaded.Snapshot); err != nil {
		t.Fatal(err)
	}
	for _, raw := range [][]byte{diagnostic.Bytes(), incomplete.Bytes(), bytes.Replace(data, []byte("Check stock."), []byte("Check inventory."), 1)} {
		r, err := agentscopetest.ReplayCase(t.Context(), bytes.NewReader(raw), input, compareConfig, nil, nil, func(context.Context, string, agentscope.Model, *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
			t.Fatal("invalid replay executed the Agent")
			return agentscope.Message{}, nil
		})
		if err == nil || r.Status != regression.Error {
			t.Fatal(r, err)
		}
	}
}

type modelFunc func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error)

func (f modelFunc) Generate(ctx context.Context, req agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	return f(ctx, req)
}

func TestRecordedFailureAndReplay(t *testing.T) {
	rule := compileRules(t, `[{"id":"failed","type":"run.status","expected":"failed"},{"id":"code","type":"run.error_code","expected":"context.deadline_exceeded"}]`)
	data, _ := json.Marshal(cfg)
	opts := agentscopetest.RecordOptions{Run: recording.Run{Input: input, AgentType: "demo", AgentVersion: "v1", Config: data}, Rules: rule,
		Model: modelFunc(func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error) {
			return agentscope.ModelResponse{}, context.DeadlineExceeded
		})}
	result, snap, err := agentscopetest.RecordCase(t.Context(), opts, executeFor(cfg))
	agentscopetest.RequirePass(t, result, err)
	again, other, err := agentscopetest.RecordCase(t.Context(), opts, executeFor(cfg))
	agentscopetest.RequirePass(t, again, err)
	if result.ID == again.ID || snap.Run.ID == other.Run.ID {
		t.Fatal("reused case or run ID")
	}
	var buf bytes.Buffer
	if err := snapshotfile.WriteReplaySnapshot(&buf, snap); err != nil {
		t.Fatal(err)
	}
	result, err = agentscopetest.ReplayCase(t.Context(), &buf, input, compareConfig, nil, rule, executeFor(cfg))
	agentscopetest.RequirePass(t, result, err)
	ctx, cancel := context.WithCancel(t.Context())
	result, _, err = agentscopetest.RecordCase(ctx, opts, func(context.Context, string, agentscope.Model, *agentscope.LegacyToolRegistry) (agentscope.Message, error) {
		cancel()
		return agentscope.Message{}, ctx.Err()
	})
	if result.Status != regression.Error || result.Error.Kind != "canceled" || !errors.Is(err, context.Canceled) {
		t.Fatal(result, err)
	}

	opts.Model = modelFunc(func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error) {
		return agentscope.ModelResponse{Message: agentscope.Message{Role: agentscope.RoleAssistant, ToolCalls: []agentscope.ToolCall{{ID: "call", Name: "lookup", Arguments: json.RawMessage("{")}}}}, nil
	})
	result, _, err = agentscopetest.RecordCase(t.Context(), opts, executeFor(cfg))
	var writeErr *recording.WriteError
	if result.Status != regression.Error || result.Error.Stage != "record" || !errors.As(err, &writeErr) {
		t.Fatal(result, err)
	}
}
