# AgentScope

AgentScope 为 Go Agent 提供执行录制、离线重放和回归测试。原生 Agent、Eino Graph 与 Worker 共用 Scope 和 Run。Agent 负责决策和并发调度，SDK 在模型和工具边界记录执行证据。

[公共 API](docs/reference/public-api.md) · [接入指南](docs/guides/) · [Runtime 与 Worker](runtime/) · [OpenTelemetry](observability/otel/) · [English](#english)

## 本地跑通一次录制和重放

使用 Go 1.27，在仓库根目录执行以下命令。录制文件需使用新路径。示例包含流式模型和并行工具，在本地运行，无需密钥或 MySQL。

```sh
go run ./examples/custom-agent -record baseline.json
go run ./examples/custom-agent -replay baseline.json -reverse
go run ./cmd/agentscope inspect snapshot baseline.json --json
```

两次回答均为 `1,4`。第二次会显示 `model_exec=0 tool_exec=0`。默认重放按调用身份匹配，允许并行分支改变顺序。对调用开始顺序有要求时，在 RunOptions 开启 StrictReplay 并提供业务证据。

## 选择接入方式

| 场景 | 入口 |
| --- | --- |
| 自有模型和工具 | [两轮 Agent](examples/custom-agent/) 演示 ModelExecutor、StreamingModel 和 ToolExecutor |
| 商品查询 | [Demo](examples/demo/) 使用 DeepSeek，在 Record 模式下写入 MySQL |
| Eino | `go run ./examples/eino -mode live` 默认运行本地模拟模型。[录制指南](integrations/eino/docs/record-replay.md) |
| 可观测性 | `go run ./examples/otel` 在本地验证原生和 Eino 调用 |
| 持久化任务 | [Runtime 和 Worker](runtime/README.md) 提供租约、Checkpoint、结果查询和事件订阅 |

商品示例从进程环境或本地 `.env` 读取 `DEEPSEEK_API_KEY`、可选的 `DEEPSEEK_MODEL`、`DEEPSEEK_BASE_URL` 和 `AGENTSCOPE_MYSQL_DSN`。Live 和 Record 会发出真实模型请求，可能产生费用。Replay 只需要录制库和相同的模型配置。

```sh
go run ./examples/demo -mode record
go run ./examples/demo -mode replay -run-id RUN_ID
go run ./cmd/agentscope runs --status succeeded --limit 10
go run ./cmd/agentscope export run RUN_ID --format replay --out run.json
```

## 分析和回归

```sh
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json
go run ./cmd/agentscope eval snapshot testdata/snapshots/sync.json --rules testdata/evaluate/sdk-budget.json
go run ./cmd/agentscope test --suite testdata/regression/suite.json --json
```

最后一条命令演示通过、违规和证据不足，预期返回 1。详见[样本](testdata/)和[测试说明](docs/testing.md)。

**数据切换**　只支持新录制的 3.0.0 快照和新的 Recording 空库基线。旧文件需要重新录制。停止原服务后，为 Recording 与 Runtime 一起准备新库。迁移不会自动删除旧表。原始快照包含业务数据，限制访问范围。对外排查时使用 diagnostic 导出。

## English

AgentScope records model and tool calls in Go. Run the first three commands above to record a local two-round agent, replay it with reversed scheduling and inspect its trace. Replay uses recorded results and requires no provider credentials. Use strict replay to verify the agent input, configuration, invocation order, final business outcome and exhaustion of the recording.

The CLI accepts `run ID` and `snapshot PATH`. Use a fresh database and re-record older snapshots with the current SDK. Raw exports contain business data. Diagnostic exports are limited to inspection.

## License

[MIT License](LICENSE)
