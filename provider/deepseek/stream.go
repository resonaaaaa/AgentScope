package deepseek

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

type stream struct {
	body         io.ReadCloser
	lines        *bufio.Scanner
	apiKey       string
	closeOnce    sync.Once
	closeErr     error
	done         bool
	limit        int64
	hasArguments map[int]bool
}

func (a *Adapter) Call(ctx context.Context, req agentscope.ModelRequest) (agentscope.ModelResponse, error) {
	return a.Generate(ctx, req)
}

func (a *Adapter) GenerateStream(ctx context.Context, req agentscope.ModelRequest) (agentscope.ModelStream, error) {
	if ctx == nil || a == nil || a.client == nil || a.client.httpClient == nil {
		return nil, ErrInvalidResponse
	}
	dto, err := toDeepSeekRequest(req)
	if err != nil {
		return nil, err
	}
	dto.Stream = true
	res, err := a.client.send(ctx, dto)
	if err != nil {
		return nil, err
	}
	limit := a.client.maxResponseBytes
	if res.StatusCode/100 != 2 {
		defer res.Body.Close()
		body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(body)) > limit {
			return nil, ErrResponseTooLarge
		}
		return nil, parseAPIError(res.StatusCode, body, a.client.apiKey)
	}
	lines := bufio.NewScanner(res.Body)
	lines.Buffer(nil, int(limit))
	return &stream{body: res.Body, lines: lines, limit: limit, apiKey: a.client.apiKey}, nil
}

func (s *stream) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.body.Close() })
	return s.closeErr
}

func (s *stream) Recv() (agentscope.Chunk, error) {
	if s.done {
		return agentscope.Chunk{}, io.EOF
	}
	var data strings.Builder
	for s.lines.Scan() {
		line := s.lines.Text()
		if line == "" {
			if data.Len() == 0 {
				continue
			}
			return s.decode(strings.TrimSuffix(data.String(), "\n"))
		}
		if part, ok := strings.CutPrefix(line, "data:"); ok {
			if int64(data.Len()+len(part)) > s.limit {
				return agentscope.Chunk{}, ErrResponseTooLarge
			}
			data.WriteString(strings.TrimPrefix(part, " "))
			data.WriteByte('\n')
		}
	}
	if err := s.lines.Err(); err != nil {
		return agentscope.Chunk{}, err
	}
	if data.Len() > 0 {
		return s.decode(strings.TrimSuffix(data.String(), "\n"))
	}
	return agentscope.Chunk{}, io.ErrUnexpectedEOF
}

// An initial empty string may precede real fragments. Normalize only after
// the last delta, and only when arguments were explicitly present.
func (s *stream) finishArguments(c *agentscope.Chunk) {
	for _, index := range slices.Sorted(maps.Keys(s.hasArguments)) {
		if !s.hasArguments[index] {
			c.Delta.ToolCalls = append(c.Delta.ToolCalls, agentscope.ToolCallDelta{Index: index, ArgumentsDelta: "{}"})
		}
	}
	s.hasArguments = nil
}

func (s *stream) decode(data string) (agentscope.Chunk, error) {
	var c agentscope.Chunk
	if strings.TrimSpace(data) == "[DONE]" {
		s.done = true
		s.finishArguments(&c)
		if len(c.Delta.ToolCalls) > 0 {
			return c, nil
		}
		return c, io.EOF
	}
	if data == "" {
		return c, nil
	}
	var frame struct {
		Error   json.RawMessage
		Usage   *deepSeekUsage
		Choices []struct {
			Index  int
			Finish *agentscope.FinishReason `json:"finish_reason"`
			Delta  struct {
				Content string
				Calls   []struct {
					Index    *int
					ID       string
					Function struct {
						Name      string
						Arguments *string
					}
				} `json:"tool_calls"`
			}
		}
	}
	if json.Unmarshal([]byte(data), &frame) != nil {
		return c, ErrInvalidResponse
	}
	if frame.Error != nil && string(frame.Error) != "null" {
		return c, parseAPIError(200, []byte(data), s.apiKey)
	}
	if u := frame.Usage; u != nil {
		c.Usage = &agentscope.Usage{PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, TotalTokens: u.TotalTokens}
	}
	if len(frame.Choices) == 0 && frame.Usage != nil {
		return c, nil
	}
	if len(frame.Choices) != 1 || frame.Choices[0].Index != 0 {
		return c, ErrInvalidResponse
	}
	choice := frame.Choices[0]
	c.FinishReason = choice.Finish
	c.Delta.Content = choice.Delta.Content
	for _, d := range choice.Delta.Calls {
		if d.Index == nil {
			return agentscope.Chunk{}, ErrInvalidResponse
		}
		delta := agentscope.ToolCallDelta{Index: *d.Index, ID: d.ID, Name: d.Function.Name}
		if arg := d.Function.Arguments; arg != nil {
			if s.hasArguments == nil {
				s.hasArguments = make(map[int]bool)
			}
			delta.ArgumentsDelta = *arg
			s.hasArguments[*d.Index] = s.hasArguments[*d.Index] || *arg != ""
		}
		c.Delta.ToolCalls = append(c.Delta.ToolCalls, delta)
	}
	if c.FinishReason != nil {
		s.finishArguments(&c)
	}
	return c, nil
}
