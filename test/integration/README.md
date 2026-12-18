# Phase 4 集成测试

为测试准备一个独立的 MySQL 8.0 schema，账户需能执行迁移并读写测试表。测试只读取 AGENTSCOPE_MYSQL_TEST_DSN 连接测试库，自动应用嵌入迁移，并在结束时按 Run ID 清理本次数据。库与表可供下一次运行复用。

PowerShell 中可单独运行离线重放验收。

```powershell
$env:AGENTSCOPE_MYSQL_TEST_DSN = 'test_user:test_password@tcp(127.0.0.1:3306)/agentscope_integration'
go test -v -count=1 ./test/integration -run '^TestMySQLRecordReplay$'
```

测试用本地 TLS 服务录制商品和库存查询。关闭模型服务及写入连接池后，由新连接池读取并重放。测试检查结果、完整事件消费、结束时的调用计数，以及偏离和损坏记录的诊断。Tripwire 的拦截范围是注入的 HTTP Transport 和已注册的工具 Executor。

本地缺少测试 DSN 时会跳过该测试。CI 的 MySQL Job 提供专用服务和 DSN，并检查集成测试实际通过。另有 MySQL 存储层测试需要空 schema，运行整仓单元测试时可省略测试 DSN。

真实 DeepSeek E2E 默认跳过。需要验证真实录制时，在同一个测试环境中提供 DEEPSEEK_API_KEY，并显式开启以下测试。可以通过 DEEPSEEK_MODEL 和 DEEPSEEK_BASE_URL 选择模型和端点。

```powershell
$env:AGENTSCOPE_LIVE_E2E = '1'
go test -v -count=1 ./test/integration -run '^TestLiveDeepSeekRecordReplay$'
```

若 MySQL 无法连接，检查测试 DSN 指向的 schema 和账户权限。若录制因模型返回的调用顺序或响应不一致而失败，可先检查本地模型桩用例是否通过，再检查真实模型的回答。

## M2.4 回归测试

默认测试通过本地 TLS Provider 和内存 Recorder 验证基线、候选及修复后的候选。从临时目录导出的快照再交给编译后的 CLI，检查规则结果与 Sequence 一致。严格离线重放使用仓库中的 [replay-stock.json](../../testdata/regression/replay-stock.json)。

```bash
go test -v -count=1 ./agentscopetest -run '^TestStrictReplay$'
go test -v -count=1 ./test/integration -run '^TestControlledProviderRegression$'
go test -v -count=1 ./cmd/agentscope -run '^TestMySQLCLI$'
```

下面的测试可放在本仓库 `agentscopetest/` 下。项目接入时，将 `demoagent.NewAgent` 换成自己的 Agent 构造和执行函数，并使用该项目当前的配置、输入与工具定义。

```go
package agentscopetest_test

import (
    "bytes"
    "context"
    "encoding/json"
    "errors"
    "os"
    "testing"

    "github.com/resonaaaaa/AgentScope/agentscope"
    "github.com/resonaaaaa/AgentScope/agentscopetest"
    "github.com/resonaaaaa/AgentScope/internal/demoagent"
)

func TestStockReplayExample(t *testing.T) {
    file, err := os.Open("../testdata/regression/replay-stock.json")
    if err != nil {
        t.Fatal(err)
    }
    t.Cleanup(func() { _ = file.Close() })

    cfg := demoagent.AgentConfig{
        ModelName: "fixture", MaxModelCall: 2,
        SystemPrompt: "Use lookup and return JSON.",
    }
    compare := func(saved json.RawMessage) error {
        var recorded demoagent.AgentConfig
        if err := json.Unmarshal(saved, &recorded); err != nil {
            return err
        }
        want, _ := json.Marshal(cfg)
        got, _ := json.Marshal(recorded)
        if !bytes.Equal(want, got) {
            return errors.New("Agent config differs")
        }
        return nil
    }
    tools := []agentscope.ToolDefinition{{
        Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`),
    }}
    result, err := agentscopetest.ReplayCase(
        t.Context(), file, "Check stock.", compare, tools, nil,
        func(ctx context.Context, input string, model agentscope.Model, tools *agentscope.ToolRegistry) (agentscope.Message, error) {
            return demoagent.NewAgent(model, tools, cfg).Run(ctx, input)
        },
    )
    agentscopetest.RequirePass(t, result, err)
}
```

真实 Provider 的 M2.4 用例使用独立的内存 Recorder，每案最多两次模型请求。仅在准备好 `DEEPSEEK_API_KEY` 和 `DEEPSEEK_MODEL` 并决定运行真实请求后启用。`DEEPSEEK_BASE_URL` 可选。

```powershell
$env:AGENTSCOPE_LIVE_E2E = '1'
go test -v -count=1 ./test/integration -run '^TestLiveProviderRegression$'
```
