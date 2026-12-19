package deepseek

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

const (
	defaultBaseURL      = "https://api.deepseek.com"
	chatCompletionsPath = "/chat/completions"
	defaultResponseSize = 8 << 20
	defaultHTTPTimeout  = 30 * time.Second
)

var (
	ErrInvalidResponse  = errors.New("invalid DeepSeek response")
	ErrResponseTooLarge = errors.New("DeepSeek response exceeds size limit")
)

// APIError describes an error returned by DeepSeek.
type APIError struct {
	StatusCode   int
	ProviderType string
	Code         string
	Message      string
	cause        error
}

var _ agentscope.SemanticError = (*APIError)(nil)

func (e *APIError) ErrorKind() agentscope.ErrorKind { return agentscope.ErrorKindProvider }
func (e *APIError) ErrorCode() string {
	if e == nil {
		return "deepseek.http.unknown"
	}
	return fmt.Sprintf("deepseek.http.%d", e.StatusCode)
}

func (e *APIError) Error() string {
	if e == nil {
		return "DeepSeek API error"
	}
	description := fmt.Sprintf("DeepSeek API error (HTTP %d)", e.StatusCode)
	if e.ProviderType != "" {
		description += ": " + e.ProviderType
	}
	if e.Code != "" {
		description += " [" + e.Code + "]"
	}
	if e.Message != "" {
		description += ": " + e.Message
	}
	return description
}

func (e *APIError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// Client sends DeepSeek DTOs over HTTPS.
type Client struct {
	httpClient       *http.Client
	apiKey           string
	baseURL          string
	maxResponseBytes int64
}

// NewClient creates a client. An empty base URL uses the DeepSeek default.
func NewClient(apiKey, baseURL string, httpClient *http.Client) (*Client, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("DeepSeek API key is empty")
	}
	if strings.TrimSpace(apiKey) != apiKey {
		return nil, errors.New("DeepSeek API key has leading or trailing whitespace")
	}
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || parsed.Scheme != "https" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("invalid DeepSeek base URL")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	clientCopy := *httpClient
	clientCopy.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{
		httpClient:       &clientCopy,
		apiKey:           apiKey,
		baseURL:          strings.TrimRight(baseURL, "/"),
		maxResponseBytes: defaultResponseSize,
	}, nil
}

// createChatCompletion sends one non-streaming request and decodes its response.
func (c *Client) createChatCompletion(ctx context.Context, request deepSeekRequest) (deepSeekResponse, error) {
	if c == nil || c.httpClient == nil {
		return deepSeekResponse{}, errors.New("DeepSeek client is not configured")
	}
	if ctx == nil {
		return deepSeekResponse{}, errors.New("DeepSeek context is nil")
	}
	if request.Stream {
		return deepSeekResponse{}, errors.New("streaming DeepSeek requests are not supported")
	}
	httpResponse, err := c.send(ctx, request)
	if err != nil {
		return deepSeekResponse{}, err
	}
	defer httpResponse.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(httpResponse.Body, c.maxResponseBytes+1))
	if err != nil {
		return deepSeekResponse{}, fmt.Errorf("read DeepSeek response: %w", err)
	}
	if int64(len(responseBody)) > c.maxResponseBytes {
		return deepSeekResponse{}, ErrResponseTooLarge
	}

	if httpResponse.StatusCode < 200 || httpResponse.StatusCode >= 300 {
		return deepSeekResponse{}, parseAPIError(httpResponse.StatusCode, responseBody, c.apiKey)
	}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return deepSeekResponse{}, fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	if len(envelope.Error) > 0 && string(envelope.Error) != "null" {
		return deepSeekResponse{}, parseAPIError(httpResponse.StatusCode, responseBody, c.apiKey)
	}
	var result deepSeekResponse
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return deepSeekResponse{}, fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	return result, nil
}

func parseAPIError(status int, body []byte, apiKey string) *APIError {
	result := &APIError{StatusCode: status}
	fallback := http.StatusText(status)
	if status >= 200 && status < 300 {
		fallback = "provider returned an error"
	}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || len(envelope.Error) == 0 || string(envelope.Error) == "null" {
		result.Message = fallback
		result.cause = ErrInvalidResponse
		return result
	}
	var provider struct {
		Type    string          `json:"type"`
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(envelope.Error, &provider); err != nil {
		result.Message = fallback
		result.cause = ErrInvalidResponse
		return result
	}
	result.ProviderType = redactAPIKey(provider.Type, apiKey)
	result.Message = redactAPIKey(provider.Message, apiKey)
	if len(provider.Code) > 0 && string(provider.Code) != "null" {
		if err := json.Unmarshal(provider.Code, &result.Code); err != nil {
			result.Code = string(provider.Code)
		}
		result.Code = redactAPIKey(result.Code, apiKey)
	}
	if result.Message == "" {
		result.Message = fallback
	}
	return result
}

func redactAPIKey(value, apiKey string) string {
	return strings.ReplaceAll(value, apiKey, "[REDACTED]")
}

func (c *Client) send(ctx context.Context, request deepSeekRequest) (*http.Response, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode DeepSeek request: %w", err)
	}
	endpoint, err := url.JoinPath(c.baseURL, chatCompletionsPath)
	if err != nil {
		return nil, fmt.Errorf("build DeepSeek endpoint: %w", err)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build DeepSeek request: %w", err)
	}
	httpRequest.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpRequest.Header.Set("Content-Type", "application/json")
	if request.Stream {
		httpRequest.Header.Set("Accept", "text/event-stream")
	} else {
		httpRequest.Header.Set("Accept", "application/json")
	}

	httpResponse, err := c.httpClient.Do(httpRequest)
	if err != nil {
		return nil, fmt.Errorf("send DeepSeek request: %w", err)
	}
	return httpResponse, nil
}
