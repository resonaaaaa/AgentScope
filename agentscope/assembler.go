package agentscope

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

type Chunk struct {
	Delta        ChunkDelta
	FinishReason *FinishReason
	Usage        *Usage
}
type ChunkDelta struct {
	Content   string
	ToolCalls []ToolCallDelta
}
type ToolCallDelta struct {
	Index                    int
	ID, Name, ArgumentsDelta string
}

type assemblyState uint8

const (
	assemblyActive assemblyState = iota
	assemblyCompleted
	assemblyAborted
	assemblyFailed
)

type assembler struct {
	state  assemblyState
	text   strings.Builder
	tools  map[int]ToolCallDelta
	reason *FinishReason
	usage  *Usage
}

// partial retains sparse indexes and unfinished arguments. It is never used
// as a successful response or serialized as a separate recording event.
func (a *assembler) partial() Chunk {
	c := Chunk{Delta: ChunkDelta{Content: a.text.String()}}
	for _, index := range slices.Sorted(maps.Keys(a.tools)) {
		c.Delta.ToolCalls = append(c.Delta.ToolCalls, a.tools[index])
	}
	if a.reason != nil {
		reason := *a.reason
		c.FinishReason = &reason
	}
	if a.usage != nil {
		usage := *a.usage
		c.Usage = &usage
	}
	return c
}

func (a *assembler) abort() {
	if a.state == assemblyActive {
		a.state = assemblyAborted
	}
}
func (a *assembler) apply(c Chunk) error {
	if a.state != assemblyActive {
		return ErrModelProtocol
	}
	hasDelta := c.Delta.Content != "" || len(c.Delta.ToolCalls) != 0
	if !hasDelta && c.FinishReason == nil && c.Usage == nil {
		return nil
	}

	a.state = assemblyFailed
	// After FinishReason, a nonempty chunk must contain only trailing Usage.
	if a.reason != nil && (hasDelta || c.FinishReason != nil) {
		return ErrModelProtocol
	}
	if a.usage != nil && c.Usage != nil {
		return ErrModelProtocol
	}
	// Stage every affected tool before changing the accumulated prefix.
	pending := make(map[int]ToolCallDelta)
	for _, d := range c.Delta.ToolCalls {
		prev, ok := pending[d.Index]
		if !ok {
			prev = a.tools[d.Index]
		}
		if d.Index < 0 || prev.ID != "" && d.ID != "" && prev.ID != d.ID || prev.Name != "" && d.Name != "" && prev.Name != d.Name {
			return ErrModelProtocol
		}
		prev.Index = d.Index
		if d.ID != "" {
			prev.ID = d.ID
		}
		if d.Name != "" {
			prev.Name = d.Name
		}
		prev.ArgumentsDelta += d.ArgumentsDelta
		pending[d.Index] = prev
	}
	if a.tools == nil && len(pending) > 0 {
		a.tools = make(map[int]ToolCallDelta)
	}
	for i, d := range pending {
		a.tools[i] = d
	}
	a.text.WriteString(c.Delta.Content)
	if c.FinishReason != nil {
		v := *c.FinishReason
		a.reason = &v
	}
	if c.Usage != nil {
		v := *c.Usage
		a.usage = &v
	}
	a.state = assemblyActive
	return nil
}
func (a *assembler) complete() (ModelResponse, error) {
	if a.state != assemblyActive {
		return ModelResponse{}, ErrModelProtocol
	}
	a.state = assemblyFailed
	resp := ModelResponse{Message: Message{Role: RoleAssistant, Content: a.text.String()}, Usage: a.usage}
	if a.reason != nil {
		resp.FinishReason = *a.reason
	}
	for i := 0; i < len(a.tools); i++ {
		d, ok := a.tools[i]
		if !ok {
			return ModelResponse{}, ErrModelProtocol
		}
		resp.Message.ToolCalls = append(resp.Message.ToolCalls, ToolCall{ID: d.ID, Name: d.Name, Arguments: json.RawMessage(d.ArgumentsDelta)})
	}
	if !validResponse(resp) {
		return ModelResponse{}, ErrModelProtocol
	}
	a.state = assemblyCompleted
	return resp, nil
}
