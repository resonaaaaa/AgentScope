package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/joho/godotenv"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

func TestDeepSeekStreamEmptyArguments(t *testing.T) {
	s := new(stream)
	c, err := s.decode(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":""}},{"index":1,"function":{"arguments":""}}]}}]}`)
	if err != nil || c.Delta.ToolCalls[0].ArgumentsDelta != "" {
		t.Fatal(c, err)
	}
	c, err = s.decode(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`)
	if err != nil || len(c.Delta.ToolCalls) != 2 || c.Delta.ToolCalls[1].Index != 1 || c.Delta.ToolCalls[1].ArgumentsDelta != "{}" {
		t.Fatal(c, err)
	}
}

func TestDeepSeekStream(t *testing.T) {
	client, _ := newTLSClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req deepSeekRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil || !req.Stream {
			t.Error("missing stream flag")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `: ping

data: {"choices":[{"delta":{"content":"Hi","tool_calls":[{"index":0,"id":"a","function":{"name":"f","arguments":"{"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}

data: {"choices":[],"usage":{"total_tokens":9}}

data: [DONE]

`)
	})
	req := as.ModelRequest{Model: "test", Messages: []as.Message{{Role: as.RoleUser, Content: "Hello"}}}
	s, err := requireAdapter(t, client).GenerateStream(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := s.Recv()
	if err != nil || c.Delta.Content != "Hi" || len(c.Delta.ToolCalls) != 1 || c.Delta.ToolCalls[0].ID != "a" {
		t.Fatal(c, err)
	}
	c, err = s.Recv()
	if err != nil || c.FinishReason == nil || *c.FinishReason != "tool_calls" || c.Delta.ToolCalls[0].ArgumentsDelta != "}" {
		t.Fatal(c, err)
	}
	c, err = s.Recv()
	if err != nil || c.Usage == nil || c.Usage.TotalTokens != 9 {
		t.Fatal(c, err)
	}
	if _, err = s.Recv(); err != io.EOF {
		t.Fatal(err)
	}
}

func TestDeepSeekStreamErrors(t *testing.T) {
	for data, want := range map[string]error{"": io.ErrUnexpectedEOF, "data: {\n\n": ErrInvalidResponse, "data: {}\n\n": ErrInvalidResponse} {
		client, _ := newTLSClient(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, data) })
		s, err := requireAdapter(t, client).GenerateStream(t.Context(), as.ModelRequest{Model: "test", Messages: []as.Message{{Role: as.RoleUser, Content: "Hello"}}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.Recv()
		s.Close()
		if !errors.Is(err, want) {
			t.Fatal(err)
		}
	}
}

func TestSDKDeepSeekLive(t *testing.T) {
	if os.Getenv("AGENTSCOPE_TEST_DEEPSEEK") != "1" {
		t.Skip("opt in to a real DeepSeek request")
	}
	_ = godotenv.Load("../../.env")
	client, err := NewClient(os.Getenv("DEEPSEEK_API_KEY"), "", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	a := requireAdapter(t, client)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	scope, err := as.NewScope(as.ScopeConfig{Mode: as.ModeLive})
	if err != nil {
		t.Fatal(err)
	}
	run, err := scope.StartRun(ctx, as.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	req := as.ModelRequest{Model: os.Getenv("DEEPSEEK_MODEL"), Messages: []as.Message{{Role: as.RoleUser, Content: "Reply OK"}}}
	limit := 16
	req.Parameters.MaxTokens = &limit
	resp, _, err := run.ModelCall(ctx, req, a, as.ModelCallOptions{})
	if err != nil || resp.Message.Content == "" {
		t.Fatalf("sync: %v", err)
	}
	s, _, err := run.StreamModelCall(ctx, req, a, as.ModelCallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for {
		_, err = s.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	resp, err = s.Result()
	if err != nil || resp.Message.Content == "" {
		t.Fatalf("stream: %v", err)
	}
	if err = run.Finish(ctx, as.RunOutcome{Status: as.RunStatusSucceeded}); err != nil {
		t.Fatal(err)
	}
	if err = scope.Close(); err != nil {
		t.Fatal(err)
	}
}
