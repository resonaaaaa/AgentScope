package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// Mock is a deterministic, credential-free model for the four example programs.
type Mock struct{}

func (Mock) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) { return Mock{}, nil }
func (m Mock) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	reader, err := m.Stream(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.ConcatMessageStream(reader)
}
func (Mock) Stream(ctx context.Context, input []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	results := map[string]string{}
	for _, msg := range input {
		if msg.Role == schema.Tool {
			results[msg.ToolCallID] = msg.Content
		}
	}
	call := func(i int, name, args string) schema.ToolCall {
		return schema.ToolCall{Index: &i, ID: name, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: args}}
	}
	first := &schema.Message{Role: schema.Assistant}
	last := &schema.Message{Role: schema.Assistant, ResponseMeta: &schema.ResponseMeta{FinishReason: "tool_calls"}}
	switch len(results) {
	case 0:
		first.ToolCalls = []schema.ToolCall{call(0, "search_language", "{}"), call(1, "search_ecosystem", "{}"), call(2, "compare_benchmark", "{}")}
	case 3:
		var sample struct{ Baseline, Candidate int }
		if err := json.Unmarshal([]byte(results["compare_benchmark"]), &sample); err != nil {
			return nil, err
		}
		first.ToolCalls = []schema.ToolCall{call(0, "calculate", fmt.Sprintf(`{"baseline":%d,"candidate":%d}`, sample.Baseline, sample.Candidate))}
	case 4:
		first.Content = results["search_language"] + " 生态示例 " + results["search_ecosystem"] + "。"
		last.Content = "演示数据的吞吐量提升 " + results["calculate"] + "，不能据此判断语言性能。重视交付速度可选 Go，需要精细控制内存可选 Rust。"
		last.ResponseMeta.FinishReason = "stop"
	default:
		return nil, errors.New("unexpected research history")
	}
	return schema.StreamReaderFromArray([]*schema.Message{first, last}), nil
}
