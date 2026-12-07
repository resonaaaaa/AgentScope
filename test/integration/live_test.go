// Test coverage:
// - Explicitly enabled DeepSeek recording and offline replay through MySQL.
package integration

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/demoagent"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
)

func TestLiveDeepSeekRecordReplay(t *testing.T) {
	if os.Getenv("AGENTSCOPE_LIVE_E2E") != "1" {
		t.Skip("set AGENTSCOPE_LIVE_E2E=1 to enable real API requests")
	}
	apiKey := os.Getenv("DEEPSEEK_API_KEY")
	if apiKey == "" || os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN") == "" {
		t.Fatal("live E2E requires DEEPSEEK_API_KEY and AGENTSCOPE_MYSQL_TEST_DSN")
	}
	ctx := phaseContext(t)
	dsn, cleanupDB := prepareDatabase(t, ctx)
	writerDB := openPool(t, ctx, dsn)
	writer := newStore(t, writerDB)
	modelName := os.Getenv("DEEPSEEK_MODEL")
	if modelName == "" {
		modelName = "deepseek-flash"
	}
	config := productConfig(modelName)
	run := newRun(t, cleanupDB, config)
	var counts callCounts
	transport := http.DefaultTransport.(*http.Transport).Clone()
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{
		Transport: countedTransport{base: transport, counter: &counts.http},
		Timeout:   30 * time.Second,
	}
	model := newProvider(t, apiKey, os.Getenv("DEEPSEEK_BASE_URL"), client)
	want, err := recordProduct(t, ctx, writer, run, config, model, &counts)
	if err != nil {
		assertNoSecret(t, apiKey, err.Error())
		t.Fatalf("live recording failed (%T)", err)
	}
	savedSnapshot, err := writer.Snapshot(ctx, run.ID)
	saved := savedSnapshot.Run
	events := savedSnapshot.Events
	if err != nil {
		t.Fatal(err)
	}
	assertSnapshotHasNoSecret(t, apiKey, saved, events)
	firstTool := ""
	toolsSeen := make(map[string]bool)
	for _, event := range events {
		if event.Kind == recording.EventToolCallFinished && event.Error == nil {
			if firstTool == "" {
				firstTool = event.ToolName
			}
			toolsSeen[event.ToolName] = true
		}
	}
	if want.Content == "" || !toolsSeen["get_product_info"] || !toolsSeen["get_inventory"] {
		t.Fatal("live recording did not complete both product queries and answer")
	}
	if err := writerDB.Close(); err != nil {
		t.Fatal(err)
	}
	transport.CloseIdleConnections()

	reader := newStore(t, openPool(t, ctx, dsn))
	baseURL := os.Getenv("DEEPSEEK_BASE_URL")
	guardedModel := newProvider(t, apiKey, baseURL, &http.Client{
		Transport: &replay.TripwireRoundTripper{Target: "deepseek"},
		Timeout:   30 * time.Second,
	})

	t.Run("offline replay", func(t *testing.T) {
		counts.assertNoCalls(t)
		session := openSession(t, ctx, reader, run.ID)
		assertReplaySuccess(t, ctx, session, config, run, want)
	})

	t.Run("model tripwire blocks live transport", func(t *testing.T) {
		counts.assertNoCalls(t)
		session := openSession(t, ctx, reader, run.ID)
		tools := registerProductTools(t, func(tool agentscope.RegisteredTool) agentscope.RegisteredTool {
			tool.Executor = replayTool(t, session, tool.Definition.Name)
			return tool
		})
		agent := demoagent.NewAgent(guardedModel, tools, config)
		_, err := replay.ReplayRun(ctx, session, run.Input, configComparer(config), func(ctx context.Context) (agentscope.Message, error) {
			return agent.Run(ctx, run.Input)
		})
		assertTripwireFailure(t, err, apiKey, "deepseek")
	})

	t.Run("tool tripwire blocks live tool entry", func(t *testing.T) {
		counts.assertNoCalls(t)
		session := openSession(t, ctx, reader, run.ID)
		tools := registerProductTools(t, func(tool agentscope.RegisteredTool) agentscope.RegisteredTool {
			tool.Executor = &replay.TripwireToolExecutor{Name: tool.Definition.Name}
			return tool
		})
		agent := demoagent.NewAgent(replayModel(t, session), tools, config)
		_, err := replay.ReplayRun(ctx, session, run.Input, configComparer(config), func(ctx context.Context) (agentscope.Message, error) {
			return agent.Run(ctx, run.Input)
		})
		assertTripwireFailure(t, err, apiKey, firstTool)
	})
}

func assertTripwireFailure(t *testing.T, err error, apiKey, target string) {
	t.Helper()
	var failure *replay.ReplayError
	if !errors.As(err, &failure) || failure.Kind != replay.ErrKindTripwire {
		t.Fatalf("expected Tripwire ReplayError, got %v", err)
	}
	assertNoSecret(t, apiKey, err.Error())
	if target != "" && !strings.Contains(failure.Message, target) {
		t.Fatalf("expected Tripwire target %q in %q", target, failure.Message)
	}
}
