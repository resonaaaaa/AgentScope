package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	integration "github.com/resonaaaaa/AgentScope/integrations/eino"
)

type native struct {
	info *schema.ToolInfo
	call func(context.Context, string) (string, error)
}

func (n native) Info(context.Context) (*schema.ToolInfo, error) { return n.info, nil }
func (n native) InvokableRun(ctx context.Context, args string, _ ...tool.Option) (string, error) {
	return n.call(ctx, args)
}

// Tools combines local reference data and a calculator. No external services are needed.
func Tools() (*integration.ToolsNode, error) {
	return buildTools(func(context.Context, string) error { return nil })
}

func buildTools(before func(context.Context, string) error) (*integration.ToolsNode, error) {
	registry := as.NewToolRegistry()
	for _, item := range []struct{ name, description, data string }{
		{"search_ecosystem", "查询 Go 和 Rust 网络生态，无需参数", `{"Go":"net/http","Rust":"Tokio + Axum"}`},
		{"compare_benchmark", "读取演示吞吐量，单位 req/s，无需参数", `{"baseline":100,"candidate":125,"synthetic":true}`},
	} {
		err := registry.Register(as.ToolDefinition{Name: item.name, Description: item.description, Parameters: []byte(`{"type":"object"}`)}, as.ToolExecutorFunc(func(ctx context.Context, req as.ToolCallRequest) (as.ToolResult, error) {
			if err := before(ctx, req.Name); err != nil {
				return as.ToolResult{}, err
			}
			return as.ToolResult{Output: []byte(item.data)}, nil
		}))
		if err != nil {
			return nil, err
		}
	}
	tools, err := integration.ToolsFromRegistry(registry)
	if err != nil {
		return nil, err
	}
	tools = append(tools, native{&schema.ToolInfo{Name: "search_language", Desc: "查询 Go 和 Rust 的并发机制，无需参数"}, func(ctx context.Context, _ string) (string, error) {
		if err := before(ctx, "search_language"); err != nil {
			return "", err
		}
		return "Go 使用 goroutine 和 GC，Rust 使用所有权和 async/await。", nil
	}}, native{&schema.ToolInfo{Name: "calculate", Desc: "计算相对提升百分比", ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
		"baseline": {Type: schema.Number, Required: true}, "candidate": {Type: schema.Number, Required: true},
	})}, func(ctx context.Context, args string) (string, error) {
		if err := before(ctx, "calculate"); err != nil {
			return "", err
		}
		var v struct{ Baseline, Candidate *float64 }
		if json.Unmarshal([]byte(args), &v) != nil || v.Baseline == nil || v.Candidate == nil || *v.Baseline <= 0 {
			return "", errors.New("expected positive baseline and numeric candidate")
		}
		return fmt.Sprintf("%.1f%%", (*v.Candidate / *v.Baseline - 1)*100), nil
	}})
	return integration.NewToolsNode(tools, integration.ToolConfig{})
}
