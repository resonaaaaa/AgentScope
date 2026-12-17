// Test coverage:
// - Blocked HTTP requests close their bodies without reading them.
// - Replay uses recorded dependencies and blocks bypasses at both entry points.
package replay_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/demoagent"
	"github.com/resonaaaaa/AgentScope/provider/deepseek"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
)

// replayFailure as
type requestBodyProbe struct {
	reads  int
	closes int
}

func (b *requestBodyProbe) Read([]byte) (int, error) {
	b.reads++
	return 0, io.EOF
}

func (b *requestBodyProbe) Close() error {
	b.closes++
	return nil
}

func TestTripwireRoundTripperClosesRequestBody(t *testing.T) {
	body := &requestBodyProbe{}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://127.0.0.1:1/test", body)
	if err != nil {
		t.Fatal(err)
	}
	guard := &replay.TripwireRoundTripper{Target: "deepseek"}
	response, err := guard.RoundTrip(req)
	replayFailure(t, err, replay.ErrKindTripwire, "", 0)
	if response != nil || body.closes != 1 || body.reads != 0 {
		t.Fatalf("blocked HTTP request: response=%#v closes=%d reads=%d", response, body.closes, body.reads)
	}
}

func TestTripwireNilAndEmptyTargets(t *testing.T) {
	body := &requestBodyProbe{}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://127.0.0.1:1/test", body)
	if err != nil {
		t.Fatal(err)
	}
	var nilRoundTripper *replay.TripwireRoundTripper
	if _, err := nilRoundTripper.RoundTrip(req); err == nil {
		t.Fatal("expected tripwire error")
	} else {
		replayFailure(t, err, replay.ErrKindTripwire, "", 0)
	}
	if body.closes != 1 || body.reads != 0 {
		t.Fatalf("nil round tripper body closes=%d reads=%d", body.closes, body.reads)
	}

	if _, err := (&replay.TripwireRoundTripper{}).RoundTrip(nil); err == nil {
		t.Fatal("expected tripwire error")
	} else {
		replayFailure(t, err, replay.ErrKindTripwire, "", 0)
	}

	var nilTool *replay.TripwireToolExecutor
	if _, err := nilTool.Execute(t.Context(), nil); err == nil {
		t.Fatal("expected tripwire error")
	} else {
		replayFailure(t, err, replay.ErrKindTripwire, "", 0)
	}

	if _, err := (&replay.TripwireToolExecutor{}).Execute(t.Context(), nil); err == nil {
		t.Fatal("expected tripwire error")
	} else {
		replayFailure(t, err, replay.ErrKindTripwire, "", 0)
	}
}

type replayTestToolFunc func(context.Context, json.RawMessage) (json.RawMessage, error)

func (f replayTestToolFunc) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	return f(ctx, args)
}

func lookupTools(t *testing.T, executor agentscope.LegacyToolExecutor) *agentscope.LegacyToolRegistry {
	t.Helper()
	var registry agentscope.LegacyToolRegistry
	if err := registry.Register(agentscope.RegisteredTool{
		Definition: agentscope.ToolDefinition{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)},
		Executor:   executor,
	}); err != nil {
		t.Fatal(err)
	}
	return &registry
}

func TestReplayRunGuardsRealDependencies(t *testing.T) {
	const (
		runID  = "run-offline-replay"
		secret = "test-only-unprintable-token"
	)
	ctx := t.Context()
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch requests.Add(1) {
		case 1:
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call-1","type":"function","function":{"name":"lookup","arguments":"{\"token\":\"`+secret+`\"}"}}]},"finish_reason":"tool_calls"}]}`)
		case 2:
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"item found"},"finish_reason":"stop"}]}`)
		default:
			t.Error("unexpected request to local model endpoint")
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	newModel := func(httpClient *http.Client) *deepseek.Adapter {
		t.Helper()
		client, err := deepseek.NewClient(secret, server.URL, httpClient)
		if err != nil {
			t.Fatal(err)
		}
		model, err := deepseek.NewAdapter(client)
		if err != nil {
			t.Fatal(err)
		}
		return model
	}

	toolExecutions := 0
	lookup := replayTestToolFunc(func(context.Context, json.RawMessage) (json.RawMessage, error) {
		toolExecutions++
		return json.RawMessage(`{"found":true}`), nil
	})
	config := demoagent.AgentConfig{ModelName: "stub", MaxModelCall: 2}
	configJSON, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	run := recording.Run{
		ID: runID, AgentType: "demo", AgentVersion: "v1", Input: "find an item", Config: configJSON,
	}
	store := &recording.InMemoryRecorder{}
	recordingModel, err := recording.NewRecordingModel(newModel(server.Client()), store, runID)
	if err != nil {
		t.Fatal(err)
	}
	recordingTool, err := recording.NewRecordingToolExecutor("lookup", lookup, store, runID)
	if err != nil {
		t.Fatal(err)
	}
	recordingAgent := demoagent.NewAgent(recordingModel, lookupTools(t, recordingTool), config)
	wantOutput, err := recording.RecordRun(ctx, store, run, func(ctx context.Context) (agentscope.Message, error) {
		return recordingAgent.Run(ctx, run.Input)
	})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 || toolExecutions != 1 {
		t.Fatalf("recording did not exercise both dependencies: HTTP=%d tool=%d", requests.Load(), toolExecutions)
	}
	compareConfig := func(raw json.RawMessage) error {
		var recorded demoagent.AgentConfig
		if err := json.Unmarshal(raw, &recorded); err != nil {
			return err
		}
		if !reflect.DeepEqual(recorded, config) {
			return fmt.Errorf("recorded Agent configuration differs")
		}
		return nil
	}
	guardedModel := newModel(&http.Client{Transport: &replay.TripwireRoundTripper{Target: "deepseek"}})

	for _, tt := range []struct {
		name  string
		guard string
	}{
		{name: "replay uses history"},
		{name: "model bypass is blocked", guard: "deepseek"},
		{name: "tool bypass is blocked", guard: "lookup"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			beforeRequests, beforeTools := requests.Load(), toolExecutions
			t.Cleanup(func() {
				newRequests, newTools := requests.Load()-beforeRequests, toolExecutions-beforeTools
				if newRequests != 0 || newTools != 0 {
					t.Errorf("Replay invoked real dependencies: HTTP=%d tool=%d", newRequests, newTools)
				}
			})
			session, err := replay.OpenSession(t.Context(), store, runID)
			if err != nil {
				t.Fatal(err)
			}
			replayModel, err := replay.NewReplayModel(session)
			if err != nil {
				t.Fatal(err)
			}
			replayTool, err := replay.NewReplayToolExecutor("lookup", session)
			if err != nil {
				t.Fatal(err)
			}
			var model agentscope.Model = replayModel
			var tool agentscope.LegacyToolExecutor = replayTool
			switch tt.guard {
			case "deepseek":
				model = guardedModel
			case "lookup":
				tool = &replay.TripwireToolExecutor{Name: "lookup"}
			}
			agent := demoagent.NewAgent(model, lookupTools(t, tool), config)
			result, err := replay.ReplayRun(t.Context(), session, run.Input, compareConfig, func(ctx context.Context) (agentscope.Message, error) {
				return agent.Run(ctx, run.Input)
			})
			if tt.guard != "" {
				failure := replayFailure(t, err, replay.ErrKindTripwire, "", 0)
				if !strings.Contains(failure.Message, tt.guard) || strings.Contains(err.Error(), secret) {
					t.Fatal("unexpected Tripwire diagnostic")
				}
				return
			}
			if err != nil || result.AgentErr != nil || !reflect.DeepEqual(result.Output, wantOutput) {
				t.Fatalf("replayed output = %#v, error = %v", result, err)
			}
		})
	}
}
