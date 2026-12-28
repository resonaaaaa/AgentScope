// Test coverage:
// - Client configuration and HTTPS request and response handling with local TLS servers.
// - Provider, protocol, transport, size, timeout, and cancellation errors.
// - Redirect downgrade prevention and API key redaction.
package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testAPIKey = "test-secret-api-key"

func newTLSClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(testAPIKey, server.URL, server.Client())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	clientCopy := *client
	if clientCopy.httpClient.Timeout == 0 {
		clientCopy.httpClient.Timeout = defaultHTTPTimeout
	}

	return &clientCopy, server
}

func testChatRequest() deepSeekRequest {
	content := "Hello"
	return deepSeekRequest{
		Model:    "deepseek-flash",
		Messages: []deepSeekMessage{{Role: "user", Content: &content}},
		Thinking: deepSeekThinking{Type: "disabled"},
	}
}

func TestNewClient(t *testing.T) {
	client, err := NewClient(testAPIKey, "", nil)
	if err != nil {
		t.Fatalf("default NewClient: %v", err)
	}
	if client.baseURL != defaultBaseURL || client.httpClient.Timeout != defaultHTTPTimeout ||
		client.maxResponseBytes != defaultResponseSize {
		t.Fatalf("client defaults: base URL = %q, HTTP timeout = %v, response limit = %d",
			client.baseURL, client.httpClient.Timeout, client.maxResponseBytes)
	}
	for _, baseURL := range []string{
		"http://api.deepseek.com",
		"http://localhost:8080",
		"https://user:password@example.com",
		"https://example.com?token=secret",
		"https://example.com/#fragment",
		"not-a-url",
	} {
		t.Run(baseURL, func(t *testing.T) {
			_, err := NewClient(testAPIKey, baseURL, nil)
			if err == nil || strings.Contains(err.Error(), testAPIKey) {
				t.Fatalf("NewClient(%q) error = %v", baseURL, err)
			}
		})
	}
	if _, err := NewClient("  ", "", nil); err == nil {
		t.Fatal("blank API key was accepted")
	}

	injected := &http.Client{Timeout: 2 * time.Second}
	custom, err := NewClient(testAPIKey, "https://example.com/", injected)
	if err != nil {
		t.Fatalf("custom NewClient: %v", err)
	}
	if custom.baseURL != "https://example.com" || custom.httpClient.Timeout != injected.Timeout ||
		custom.httpClient == injected || injected.CheckRedirect != nil {
		t.Fatalf("injected client configuration was not copied safely")
	}
}

func TestClientHTTPSCommunication(t *testing.T) {
	var calls atomic.Int32 // using atomic to avoid data race in parallel tests
	client, _ := newTLSClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.TLS == nil || r.Method != http.MethodPost || r.URL.Path != chatCompletionsPath {
			t.Errorf("request transport = %s %s; TLS = %v", r.Method, r.URL.Path, r.TLS != nil)
		}
		if r.Header.Get("Authorization") != "Bearer "+testAPIKey ||
			r.Header.Get("Content-Type") != "application/json" ||
			r.Header.Get("Accept") != "application/json" {
			t.Errorf("request headers were incorrect")
		}
		var body deepSeekRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		} else if body.Model != "deepseek-flash" || body.Stream || body.Thinking.Type != "disabled" ||
			len(body.Messages) != 1 || body.Messages[0].Content == nil || *body.Messages[0].Content != "Hello" {
			t.Errorf("request body = %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"Hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	})
	for range 2 {
		response, err := client.createChatCompletion(context.Background(), testChatRequest())
		if err != nil {
			t.Fatalf("createChatCompletion: %v", err)
		}
		if len(response.Choices) != 1 || response.Choices[0].Message.Content == nil ||
			*response.Choices[0].Message.Content != "Hi" || response.Usage == nil ||
			response.Usage.TotalTokens != 3 {
			t.Errorf("response = %+v", response)
		}
	}
	if calls.Load() != 2 {
		t.Errorf("server calls = %d; want 2", calls.Load())
	}
}

func TestClientAPIAndProtocolErrors(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantAPI   bool
		wantType  string
		wantCode  string
		wantCause error
	}{
		{name: "non-2xx provider error", status: 429, body: `{"error":{"type":"rate_limit","code":"slow_down","message":"Too many requests"}}`, wantAPI: true, wantType: "rate_limit", wantCode: "slow_down"},
		{name: "numeric provider code", status: 400, body: `{"error":{"type":"invalid_request","code":123,"message":"Bad request"}}`, wantAPI: true, wantType: "invalid_request", wantCode: "123"},
		{name: "HTTP 200 error envelope", status: 200, body: `{"error":{"type":"api_error","code":"failed","message":"Generation failed"}}`, wantAPI: true, wantType: "api_error", wantCode: "failed"},
		{name: "malformed non-2xx error", status: 500, body: `not-json`, wantAPI: true, wantCause: ErrInvalidResponse},
		{name: "malformed success JSON", status: 200, body: `not-json`, wantCause: ErrInvalidResponse},
		{name: "wrong choices shape", status: 200, body: `{"choices":"bad"}`, wantCause: ErrInvalidResponse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			client, _ := newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			})
			_, err := client.createChatCompletion(context.Background(), testChatRequest())
			if err == nil {
				t.Fatal("expected error")
			}
			var apiErr *APIError
			if errors.As(err, &apiErr) != tt.wantAPI {
				t.Fatalf("errors.As(APIError) = %v; error = %v", apiErr != nil, err)
			}
			if apiErr != nil && (apiErr.StatusCode != tt.status || apiErr.ProviderType != tt.wantType || apiErr.Code != tt.wantCode) {
				t.Errorf("APIError = %+v", apiErr)
			}
			if tt.wantCause != nil && !errors.Is(err, tt.wantCause) {
				t.Errorf("error = %v; want %v", err, tt.wantCause)
			}
			if calls.Load() != 1 {
				t.Errorf("server calls = %d; want 1", calls.Load())
			}
		})
	}
}

func TestClientResponseLimitAndCancellation(t *testing.T) {
	validBody := `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`
	t.Run("exact response limit", func(t *testing.T) {
		client, _ := newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, validBody)
		})
		client.maxResponseBytes = int64(len(validBody))
		if _, err := client.createChatCompletion(context.Background(), testChatRequest()); err != nil {
			t.Fatalf("response at limit: %v", err)
		}
	})
	for _, status := range []int{200, 429} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			client, _ := newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				fmt.Fprint(w, strings.Repeat("x", 65))
			})
			client.maxResponseBytes = 64
			_, err := client.createChatCompletion(context.Background(), testChatRequest())
			if !errors.Is(err, ErrResponseTooLarge) {
				t.Fatalf("error = %v; want ErrResponseTooLarge", err)
			}
		})
	}
	client, _ := newTLSClient(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(2 * time.Second):
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"late"},"finish_reason":"stop"}]}`)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := client.createChatCompletion(ctx, testChatRequest())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout error = %v; want deadline exceeded", err)
	}
	canceled, stop := context.WithCancel(context.Background())
	stop()
	_, err = client.createChatCompletion(canceled, testChatRequest())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v; want context canceled", err)
	}
	request := testChatRequest()
	request.Stream = true
	if _, err := client.createChatCompletion(context.Background(), request); err == nil {
		t.Fatal("streaming request was accepted")
	}
}

func TestClientTransportAndInputErrors(t *testing.T) {
	var nilClient *Client
	if _, err := nilClient.createChatCompletion(context.Background(), testChatRequest()); err == nil {
		t.Fatal("nil client was accepted")
	}
	client, server := newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	})
	if _, err := client.createChatCompletion(nil, testChatRequest()); err == nil {
		t.Fatal("nil context was accepted")
	}
	badRequest := testChatRequest()
	badRequest.Tools = []deepSeekTool{{Function: deepSeekFunction{Parameters: json.RawMessage(`{"type":`)}}}
	if _, err := client.createChatCompletion(context.Background(), badRequest); err == nil {
		t.Fatal("invalid request JSON was accepted")
	}
	server.Close()
	_, err := client.createChatCompletion(context.Background(), testChatRequest())
	if err == nil {
		t.Fatal("transport failure was accepted")
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) || strings.Contains(err.Error(), testAPIKey) {
		t.Fatalf("transport error = %v", err)
	}
}

func TestClientDoesNotDowngradeOrLeakAPIKey(t *testing.T) {
	var downgradeCalls atomic.Int32
	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		downgradeCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(httpTarget.Close)
	client, _ := newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Redirect(w, &http.Request{}, httpTarget.URL, http.StatusFound)
	})
	_, err := client.createChatCompletion(context.Background(), testChatRequest())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusFound || downgradeCalls.Load() != 0 {
		t.Fatalf("redirect error = %v; HTTP target calls = %d", err, downgradeCalls.Load())
	}

	client, _ = newTLSClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"error":{"type":"%s","code":"%s","message":"key %s rejected"}}`, testAPIKey, testAPIKey, testAPIKey)
	})
	_, err = client.createChatCompletion(context.Background(), testChatRequest())
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v; want APIError", err)
	}
	if strings.Contains(err.Error(), testAPIKey) || strings.Contains(apiErr.ProviderType, testAPIKey) ||
		strings.Contains(apiErr.Code, testAPIKey) || strings.Contains(apiErr.Message, testAPIKey) {
		t.Fatalf("API key appeared in error: %+v", apiErr)
	}
}
