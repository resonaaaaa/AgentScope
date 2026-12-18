package eino

import (
	"fmt"

	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

// Reuse synchronous text and metadata checks, but leave incomplete arguments
// and cross-chunk validation to the SDK assembler.
func toAgentScopeChunk(msg *schema.Message) (as.Chunk, error) {
	if msg == nil {
		return as.Chunk{}, fmt.Errorf("%w: %w: nil chunk", ErrConversion, ErrUnsupportedMessage)
	}
	frame := *msg
	if frame.Role == "" {
		frame.Role = schema.Assistant
	}
	frame.ToolCalls = nil
	if frame.Role != schema.Assistant || frame.ToolCallID != "" {
		return as.Chunk{}, fmt.Errorf("%w: %w: invalid assistant delta", ErrConversion, ErrUnsupportedMessage)
	}
	text, err := ToAgentScopeMessage(&frame)
	if err != nil {
		return as.Chunk{}, err
	}
	reason, usage, err := responseMetadata(frame.ResponseMeta)
	if err != nil {
		return as.Chunk{}, err
	}
	chunk := as.Chunk{Delta: as.ChunkDelta{Content: text.Content}, Usage: usage}
	if reason != "" {
		chunk.FinishReason = &reason
	}
	for i, call := range msg.ToolCalls {
		if call.Index == nil || *call.Index < 0 || (call.Type != "" && call.Type != "function") || len(call.Extra) != 0 {
			return as.Chunk{}, fmt.Errorf("%w: %w: invalid tool delta at position %d", ErrConversion, ErrUnsupportedToolCall, i)
		}
		chunk.Delta.ToolCalls = append(chunk.Delta.ToolCalls, as.ToolCallDelta{
			Index: *call.Index, ID: call.ID, Name: call.Function.Name, ArgumentsDelta: call.Function.Arguments,
		})
	}
	return chunk, nil
}

func toEinoChunk(chunk as.Chunk) (*schema.Message, error) {
	var reason as.FinishReason
	if chunk.FinishReason != nil {
		reason = *chunk.FinishReason
	}
	meta, err := einoMetadata(reason, chunk.Usage)
	if err != nil {
		return nil, err
	}
	msg := &schema.Message{Role: schema.Assistant, Content: chunk.Delta.Content, ResponseMeta: meta}
	for _, delta := range chunk.Delta.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{
			Index: &delta.Index, ID: delta.ID, Type: "function",
			Function: schema.FunctionCall{Name: delta.Name, Arguments: delta.ArgumentsDelta},
		})
	}
	return msg, nil
}
