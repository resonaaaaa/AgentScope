// Test coverage:
// - Record and offline Replay through independent MySQL connection pools.
// - Persisted model/tool order, complete failed runs, and zero live calls during replay.
package integration

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/demoagent"
	"github.com/resonaaaaa/AgentScope/internal/demotools"
	mysqlstorage "github.com/resonaaaaa/AgentScope/internal/storage/mysql"
	"github.com/resonaaaaa/AgentScope/provider/deepseek"
	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/resonaaaaa/AgentScope/replay"
)

const (
	fixtureAPIKey = "test-only-phase4-deepseek-key"
	productInput  = "请查询商品 P1001 的名称、价格、币种和可用库存。"
	productAnswer = "P1001: Mechanical Keyboard, USD 79.99, available: 42"
)

type modelFunc func(context.Context, agentscope.ModelRequest) (agentscope.ModelResponse, error)

func (f modelFunc) Generate(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	return f(ctx, request)
}

type toolFunc func(context.Context, json.RawMessage) (json.RawMessage, error)

func (f toolFunc) Execute(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	return f(ctx, args)
}

type callCounts struct {
	http atomic.Int32
	tool atomic.Int32
}

func (c *callCounts) assertNoCalls(t *testing.T) {
	t.Helper()
	httpCalls, toolCalls := c.http.Load(), c.tool.Load()
	t.Cleanup(func() {
		if httpDelta, toolDelta := c.http.Load()-httpCalls, c.tool.Load()-toolCalls; httpDelta != 0 || toolDelta != 0 {
			t.Errorf("replay sent %d HTTP requests and ran %d live tools", httpDelta, toolDelta)
		}
	})
}

type countedTransport struct {
	base    http.RoundTripper
	counter *atomic.Int32
}

func (t countedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.counter.Add(1)
	return t.base.RoundTrip(req)
}

func phaseContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func prepareDatabase(t *testing.T, ctx context.Context) (string, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("AGENTSCOPE_MYSQL_TEST_DSN")
	if dsn == "" {
		t.Skip("set AGENTSCOPE_MYSQL_TEST_DSN to a dedicated test schema")
	}
	if err := mysqlstorage.MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("apply integration migration: %v", err)
	}
	return dsn, openPool(t, ctx, dsn)
}

func openPool(t *testing.T, ctx context.Context, dsn string) *sql.DB {
	t.Helper()
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil || config.DBName == "" {
		t.Fatal("invalid integration MySQL DSN")
	}
	config.Timeout, config.ReadTimeout, config.WriteTimeout = 5*time.Second, 10*time.Second, 10*time.Second
	connector, err := mysqldriver.NewConnector(config)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(connector)
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

func newStore(t *testing.T, db *sql.DB) *mysqlstorage.Recorder {
	t.Helper()
	store, err := mysqlstorage.NewRecorder(db)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func newRun(t *testing.T, cleanupDB *sql.DB, config demoagent.AgentConfig) recording.Run {
	t.Helper()
	var randomID [16]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		t.Fatal(err)
	}
	id := "phase4-" + hex.EncodeToString(randomID[:])
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tx, err := cleanupDB.BeginTx(ctx, nil)
		if err != nil {
			t.Errorf("begin cleanup for %s: %v", id, err)
			return
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "DELETE FROM execution_events WHERE run_id = ?", id); err != nil {
			t.Errorf("delete events for %s: %v", id, err)
			return
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM runs WHERE id = ?", id); err != nil {
			t.Errorf("delete run %s: %v", id, err)
			return
		}
		if err := tx.Commit(); err != nil {
			t.Errorf("commit cleanup for %s: %v", id, err)
		}
	})
	return recording.Run{ID: id, Input: productInput, AgentType: "product-demo", AgentVersion: "v1", Config: data}
}

func productConfig(modelName string) demoagent.AgentConfig {
	return demoagent.AgentConfig{
		ModelName: modelName, MaxModelCall: 6,
		Parameters:   agentscope.ModelParameters{ToolChoice: agentscope.ToolChoiceAuto},
		SystemPrompt: "先用 get_product_info 查询商品，再用 get_inventory 查询库存。每轮只调用一个工具，最后根据两个工具的结果回答。",
	}
}

func newProvider(t *testing.T, apiKey, baseURL string, client *http.Client) *deepseek.Adapter {
	t.Helper()
	rawClient, err := deepseek.NewClient(apiKey, baseURL, client)
	if err != nil {
		t.Fatal(err)
	}
	model, err := deepseek.NewAdapter(rawClient)
	if err != nil {
		t.Fatal(err)
	}
	return model
}

func registerProductTools(t *testing.T, wrap func(agentscope.RegisteredTool) agentscope.RegisteredTool) *agentscope.LegacyToolRegistry {
	t.Helper()
	var registry agentscope.LegacyToolRegistry
	for _, tool := range demotools.ProductTools() {
		if err := registry.Register(wrap(tool)); err != nil {
			t.Fatal(err)
		}
	}
	return &registry
}

func recordProduct(t *testing.T, ctx context.Context, store *mysqlstorage.Recorder, run recording.Run, config demoagent.AgentConfig, model agentscope.Model, counts *callCounts) (agentscope.Message, error) {
	t.Helper()
	recordModel, err := recording.NewRecordingModel(model, store, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	registry := registerProductTools(t, func(tool agentscope.RegisteredTool) agentscope.RegisteredTool {
		original := tool.Executor
		counted := toolFunc(func(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
			counts.tool.Add(1)
			return original.Execute(ctx, arguments)
		})
		executor, err := recording.NewRecordingToolExecutor(tool.Definition.Name, counted, store, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		tool.Executor = executor
		return tool
	})
	agent := demoagent.NewAgent(recordModel, registry, config)
	return recording.RecordRun(ctx, store, run, func(ctx context.Context) (agentscope.Message, error) {
		return agent.Run(ctx, run.Input)
	})
}

func configComparer(current demoagent.AgentConfig) replay.ConfigComparer {
	return func(data json.RawMessage) error {
		var saved demoagent.AgentConfig
		if err := json.Unmarshal(data, &saved); err != nil {
			return err
		}
		if !reflect.DeepEqual(saved, current) {
			return errors.New("agent config differs")
		}
		return nil
	}
}

func replayModel(t *testing.T, session *replay.Session) *replay.ReplayModel {
	t.Helper()
	model, err := replay.NewReplayModel(session)
	if err != nil {
		t.Fatal(err)
	}
	return model
}

func replayTool(t *testing.T, session *replay.Session, name string) *replay.ReplayToolExecutor {
	t.Helper()
	tool, err := replay.NewReplayToolExecutor(name, session)
	if err != nil {
		t.Fatal(err)
	}
	return tool
}

func openSession(t *testing.T, ctx context.Context, store *mysqlstorage.Recorder, id string) *replay.Session {
	t.Helper()
	session, err := replay.OpenSession(ctx, store, id)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func testReplayAgent(t *testing.T, session *replay.Session, config demoagent.AgentConfig) *demoagent.Agent {
	t.Helper()
	tools := registerProductTools(t, func(tool agentscope.RegisteredTool) agentscope.RegisteredTool {
		tool.Executor = replayTool(t, session, tool.Definition.Name)
		return tool
	})
	return demoagent.NewAgent(replayModel(t, session), tools, config)
}

func assertReplaySuccess(t *testing.T, ctx context.Context, session *replay.Session, config demoagent.AgentConfig, run recording.Run, want agentscope.Message) {
	t.Helper()
	agent := testReplayAgent(t, session, config)
	result, err := replay.ReplayRun(ctx, session, run.Input, configComparer(config), func(ctx context.Context) (agentscope.Message, error) {
		return agent.Run(ctx, run.Input)
	})
	if err != nil || result.AgentErr != nil || !reflect.DeepEqual(result.Output, want) {
		t.Fatalf("replayed answer = %#v, agent error = %v, replay error = %v", result.Output, result.AgentErr, err)
	}
	if err := session.VerifyExhausted(); err != nil {
		t.Fatal(err)
	}
}

func assertRecordingOrder(t *testing.T, run recording.Run, events []recording.ExecutionEvent) {
	t.Helper()
	kinds := []recording.EventKind{
		recording.EventRunStarted,
		recording.EventModelCallStarted, recording.EventModelCallFinished,
		recording.EventToolCallStarted, recording.EventToolCallFinished,
		recording.EventModelCallStarted, recording.EventModelCallFinished,
		recording.EventToolCallStarted, recording.EventToolCallFinished,
		recording.EventModelCallStarted, recording.EventModelCallFinished,
		recording.EventRunFinished,
	}
	if run.Status != recording.RunSucceeded || run.RecordingStatus != recording.RecordingComplete || run.LastSequence != uint64(len(kinds)) || len(events) != len(kinds) {
		t.Fatalf("unexpected saved run: status=%s/%s, last sequence=%d, event count=%d", run.Status, run.RecordingStatus, run.LastSequence, len(events))
	}
	for i, kind := range kinds {
		event := events[i]
		if event.RunID != run.ID || event.Sequence != uint64(i+1) || event.Kind != kind {
			t.Fatalf("event %d = %s, sequence %d, run %q", i+1, event.Kind, event.Sequence, event.RunID)
		}
	}
	if events[3].ToolName != "get_product_info" || events[7].ToolName != "get_inventory" {
		t.Fatalf("tool order = %q then %q", events[3].ToolName, events[7].ToolName)
	}
}

func assertNoSecret(t *testing.T, key string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), key) {
		t.Error("credential leaked into a recording or diagnostic")
	}
}

func assertSnapshotHasNoSecret(t *testing.T, key string, run recording.Run, events []recording.ExecutionEvent) {
	t.Helper()
	assertNoSecret(t, key, run)
	assertNoSecret(t, key, events)
}

func modelServer(t *testing.T) *httptest.Server {
	t.Helper()
	var step atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer "+fixtureAPIKey {
			t.Error("unexpected model request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch step.Add(1) {
		case 1:
			writeToolCall(w, "info-1", "get_product_info", "P1001")
		case 2:
			checkToolMessage(t, r, "info-1", "Mechanical Keyboard")
			writeToolCall(w, "inventory-1", "get_inventory", "P1001")
		case 3:
			checkToolMessage(t, r, "inventory-1", "\"available_quantity\":42")
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, productAnswer)
		case 4:
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprintf(w, `{"error":{"type":"rate_limit","code":"rate_limit","message":%q}}`, "credential echoed: "+fixtureAPIKey)
		case 5:
			writeToolCall(w, "missing-1", "get_product_info", "P9999")
		default:
			t.Error("unexpected request to local model")
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func writeToolCall(w http.ResponseWriter, id, name, productID string) {
	arguments := fmt.Sprintf(`{"product_id":%q}`, productID)
	fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":%q,"type":"function","function":{"name":%q,"arguments":%q}}]},"finish_reason":"tool_calls"}]}`, id, name, arguments)
}

func checkToolMessage(t *testing.T, r *http.Request, wantID, wantContent string) {
	t.Helper()
	var request struct {
		Messages []agentscope.Message
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		t.Error(err)
		return
	}
	if len(request.Messages) == 0 {
		t.Error("missing model messages")
		return
	}
	last := request.Messages[len(request.Messages)-1]
	if last.Role != agentscope.RoleTool || last.ToolCallID != wantID || !strings.Contains(last.Content, wantContent) {
		t.Errorf("missing tool result for %s", wantID)
	}
}

func TestMySQLRecordReplay(t *testing.T) {
	ctx := phaseContext(t)
	dsn, cleanupDB := prepareDatabase(t, ctx)
	writerDB := openPool(t, ctx, dsn)
	writer := newStore(t, writerDB)
	server := modelServer(t)
	var counts callCounts
	client := *server.Client()
	client.Transport = countedTransport{base: client.Transport, counter: &counts.http}
	model := newProvider(t, fixtureAPIKey, server.URL, &client)
	config := productConfig("stub-deepseek")

	run := newRun(t, cleanupDB, config)
	want, err := recordProduct(t, ctx, writer, run, config, model, &counts)
	if err != nil || want.Content != productAnswer || counts.http.Load() != 3 || counts.tool.Load() != 2 {
		t.Fatalf("recorded answer=%q HTTP=%d tools=%d err=%v", want.Content, counts.http.Load(), counts.tool.Load(), err)
	}
	savedSnapshot, err := writer.Snapshot(ctx, run.ID)
	saved := savedSnapshot.Run
	events := savedSnapshot.Events
	if err != nil {
		t.Fatal(err)
	}
	assertRecordingOrder(t, saved, events)
	assertSnapshotHasNoSecret(t, fixtureAPIKey, saved, events)

	failed := newRun(t, cleanupDB, config)
	_, err = recordProduct(t, ctx, writer, failed, config, model, &counts)
	var apiError *deepseek.APIError
	if !errors.As(err, &apiError) || apiError.StatusCode != http.StatusTooManyRequests {
		t.Fatal("expected recorded provider HTTP 429")
	}
	assertNoSecret(t, fixtureAPIKey, err.Error())
	savedFailureSnapshot, err := writer.Snapshot(ctx, failed.ID)
	savedFailure := savedFailureSnapshot.Run
	failureEvents := savedFailureSnapshot.Events
	if err != nil {
		t.Fatal(err)
	}
	if savedFailure.Status != recording.RunFailed || savedFailure.RecordingStatus != recording.RecordingComplete || counts.http.Load() != 4 || counts.tool.Load() != 2 {
		t.Fatal("failed execution did not leave a complete recording with the expected calls")
	}
	assertSnapshotHasNoSecret(t, fixtureAPIKey, savedFailure, failureEvents)

	toolFailure := newRun(t, cleanupDB, config)
	_, err = recordProduct(t, ctx, writer, toolFailure, config, model, &counts)
	if !errors.Is(err, demoagent.ErrToolExecution) || counts.http.Load() != 5 || counts.tool.Load() != 3 {
		t.Fatalf("expected the recorded tool to fail after one execution, got %v", err)
	}
	savedToolFailureSnapshot, err := writer.Snapshot(ctx, toolFailure.ID)
	savedToolFailure := savedToolFailureSnapshot.Run
	toolEvents := savedToolFailureSnapshot.Events
	if err != nil || savedToolFailure.Status != recording.RunFailed || savedToolFailure.RecordingStatus != recording.RecordingComplete {
		t.Fatalf("expected a complete tool failure recording, got %s/%s: %v", savedToolFailure.Status, savedToolFailure.RecordingStatus, err)
	}
	assertSnapshotHasNoSecret(t, fixtureAPIKey, savedToolFailure, toolEvents)
	if err := writerDB.Close(); err != nil {
		t.Fatal(err)
	}
	server.Close()

	reader := newStore(t, openPool(t, ctx, dsn))
	counts.assertNoCalls(t)
	t.Run("offline success", func(t *testing.T) {
		session := openSession(t, ctx, reader, run.ID)
		assertReplaySuccess(t, ctx, session, config, run, want)
	})
	for _, tt := range []struct {
		name string
		run  recording.Run
		kind agentscope.ErrorKind
		code string
	}{
		{"offline historical provider error", failed, agentscope.ErrorKindProvider, "deepseek.http.429"},
		{"offline historical tool error", toolFailure, agentscope.ErrorKindUnknown, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			session := openSession(t, ctx, reader, tt.run.ID)
			agent := testReplayAgent(t, session, config)
			result, err := replay.ReplayRun(ctx, session, tt.run.Input, configComparer(config), func(ctx context.Context) (agentscope.Message, error) {
				return agent.Run(ctx, tt.run.Input)
			})
			var historical *replay.RecordedCallError
			if err != nil || !errors.As(result.AgentErr, &historical) ||
				historical.ErrorKind() != tt.kind || historical.ErrorCode() != tt.code {
				t.Fatalf("historical error was not replayed: replay=%v agent=%v", err, result.AgentErr)
			}
			assertNoSecret(t, fixtureAPIKey, result.AgentErr.Error())
			if err := session.VerifyExhausted(); err != nil {
				t.Fatal(err)
			}
		})
	}
	testReplayDivergence(t, ctx, reader, run, config, want, server.URL, &counts)
	testUnusableRecordings(t, ctx, cleanupDB, reader, run, config)
}
