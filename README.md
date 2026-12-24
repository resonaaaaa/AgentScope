# AgentScope

AgentScope 是面向 Go Agent 的执行录制、离线重放与分布式任务平台。你可以在现有 Agent 中接入 SDK，记录模型请求、流式响应和工具调用，在本地复现一次执行，或将任务交给独立 Worker 调度执行。

[快速上手](#quickstart) · [SDK 接入](#sdk) · [分析与回归](#analysis) · [Runtime 与 Worker](#runtime) · [文档](#docs) · [English](#english)

| 你想解决的问题 | 从这里开始 |
| --- | --- |
| 复现一次模型或工具调用失败 | 用 Record 保存执行过程，再用 Replay 运行自己的 Agent 逻辑 |
| 检查修改 Prompt 前后的行为变化 | 分别录制两次执行，用 Diff 定位请求、工具参数、分帧和最终结果的变化 |
| 在 CI 限制模型次数、工具调用和 Token 消耗 | 用 Eval 检查单条轨迹，用 Suite 批量运行回归案例 |
| 后台执行长任务，在 Worker 退出后继续处理 | 用 Runtime 管理任务和租约，由 Agent 在业务步骤之间保存 Checkpoint |

<a id="quickstart"></a>

## 本地跑通一次录制和重放

使用 Go 1.27，在仓库根目录执行以下命令。录制文件需使用新路径。示例包含流式模型和并行工具，在本地运行，无需密钥或 MySQL。

```sh
go run ./examples/custom-agent -record baseline.json
go run ./examples/custom-agent -replay baseline.json -reverse
go run ./cmd/agentscope inspect snapshot baseline.json --json
```

两次回答均为 `1,4`。第二次会显示 `model_exec=0 tool_exec=0`。默认重放按调用身份匹配，允许并行分支改变顺序。对调用开始顺序有要求时，在 RunOptions 开启 StrictReplay 并提供业务证据。

示例第一轮通过 3 个流式分片返回两项工具声明，并行计算 1 和 2 的平方。第二轮同步调用根据工具结果生成回答。完整录制共 13 个事件。重放时 Agent 会再次执行自己的循环，SDK 从文件恢复已接入的模型和工具调用。循环里直接发出的其他网络请求仍会执行。

<a id="sdk"></a>

## 接入已有 Agent

应用启动时创建可共享的 `Scope`，每个请求用 `StartRun` 开始独立的 `Run`。Agent 负责规划、消息历史和并发调度。SDK 在以下调用边界管理身份和执行记录。

| 业务操作 | SDK 方法 | 调用约定 |
| --- | --- | --- |
| 同步请求模型 | `Run.ModelCall` | 用稳定的分支和轮次标识调用，例如 `planner/step-1` |
| 流式请求模型 | `Run.StreamModelCall` | 读取至 EOF 后用 `Result` 取完整响应，提前退出时关闭流 |
| 执行模型声明的工具 | `Run.ExecuteTool` | 传入当前 Run 的成功模型引用和原始工具声明 |
| Agent 直接调用工具 | `Run.ExecuteToolDirect` | 为这次业务调用指定独立的工具键 |

等待并发调用结束后，用 `Run.Finish` 提交实际交付的业务结果。严格重放需要记录 Agent 类型、版本、输入、配置和完整终态，成功时还需要最终输出。它会核对调用开始顺序、结果和历史是否耗尽。具体接线见[两轮 Agent 源码](examples/custom-agent/main.go)和[公共 API](docs/reference/public-api.md)。

### 可运行示例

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

<a id="analysis"></a>

## 分析和回归

CLI 用 `run ID` 读取 MySQL 中的一次录制，用 `snapshot PATH` 读取本地文件。以下命令使用仓库内的固定样本，可独立运行。

```sh
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json
go run ./cmd/agentscope eval snapshot testdata/snapshots/sync.json --rules testdata/evaluate/sdk-budget.json
go run ./cmd/agentscope test --suite testdata/regression/suite.json --json
```

最后一条命令演示通过、违规和证据不足，预期返回 1。Diff 完成比较时返回 0，是否存在差异需查看报告的 `Changes`。详见[规则与命令](docs/guides/)、[样本](testdata/)和[测试说明](docs/testing.md)。

快照采用 **3.0.0** 格式。原始文件包含请求、参数和响应，应限制访问。对外排查时，可用第一节生成的文件导出只保留结构摘要的诊断报告。

```sh
go run ./cmd/agentscope export snapshot baseline.json --format diagnostic --out report.json
go run ./cmd/agentscope inspect snapshot report.json
```

<a id="runtime"></a>

## 分布式任务与恢复

```mermaid
flowchart LR
    A["应用提交 Task"] --> B["Runtime"]
    B --> C["MySQL 任务库"]
    D["Worker"] -->|领取与续租| B
    D --> E["Attempt 中执行 Agent"]
    E --> F["SDK Run"]
    F --> G["录制库"]
    E -->|保存恢复点与提交结果| B
    B -->|任务事件 SSE| A
```

一次 **Task** 可以有多次 **Attempt**。Worker 领取任务后获得有期限的执行权，启动时创建并绑定独立的 SDK **Run**。排查故障时，通过 `GET /v1/tasks/{id}/attempts` 找到对应的 `run_id`，再用 `inspect run RUN_ID` 查看模型和工具调用。CLI 的 `AGENTSCOPE_MYSQL_DSN` 应指向 Worker 使用的录制库。

| 进程 | 启动前的准备 | 主要职责 |
| --- | --- | --- |
| `cmd/agentscope-runtime` | 配置 `AGENTSCOPE_RUNTIME_DSN`、Owner 和 Worker 令牌，执行 `-migrate` | 接收任务、管理租约、回收超时尝试、保存结果、投递事件 |
| `cmd/agentscope-worker` | 配置 `AGENTSCOPE_RECORDING_DSN` 和 Worker 令牌，执行 `-migrate` | 注册本地 Agent、领取任务、续租、录制并提交执行结果 |

两组迁移可在同一个 MySQL 8.0 空库中执行。旧实验环境切换时，应先停止原服务，为任务和录制准备配套的新库，并重新录制旧快照。详见[架构与存储边界](docs/architecture/)。

Worker 中断后，Runtime 根据剩余尝试次数和截止时间决定能否重新排队。Agent 通过 `Execution.Checkpoint()` 保存和恢复业务状态。对外部写操作，应使用跨尝试稳定的幂等键，并通过 `Execution.Effects()` 查询已确认的结果。完整启动命令、内置 echo 示例和 SSE 订阅见 [Runtime 使用指南](runtime/README.md)。

<a id="docs"></a>

## 文档与源码

- [核心类型与调用链](docs/reference/core-types.md) · [公共 API](docs/reference/public-api.md) · [文档索引](docs/)
- [Eino 集成](integrations/eino/) · [OpenTelemetry 追踪与指标](observability/otel/)
- [执行事件](agentscope/event.go) · [严格重放](agentscope/strict.go) · [轨迹投影](trace/projection.go) · [Go 测试辅助](agentscopetest/)
- [任务模型](runtime/domain/task.go) · [Worker 注册接口](worker/registry.go) · [恢复点](worker/checkpoint.go)

## English

AgentScope helps you record, replay and test Go agents. Integrate the SDK into an existing agent to capture model requests, streamed responses and tool calls. For long-running jobs, the Runtime schedules tasks across independent workers.

[Quickstart](#en-quickstart) · [SDK integration](#en-sdk) · [Analysis and regression](#en-analysis) · [Runtime and workers](#en-runtime) · [Documentation](#en-docs) · [中文](#agentscope)

| Goal | How to get started |
| --- | --- |
| Reproduce a model or tool failure | Record a run, then replay it through your own agent loop. |
| Investigate a prompt change | Record both versions and compare requests, tool arguments, stream chunks and final outputs. |
| Enforce budgets in CI | Evaluate a single trace or run a regression suite with limits on model calls, tool calls and tokens. |
| Resume work after a worker exits | Let the Runtime manage leases and save checkpoints between application steps. |

<a id="en-quickstart"></a>

### Record and replay a local agent

Run these commands from the repository root with Go 1.27. The example uses a local model and tools, so you can run it without API keys or MySQL. Choose a fresh path for each recording.

```sh
go run ./examples/custom-agent -record baseline.json
go run ./examples/custom-agent -replay baseline.json -reverse
go run ./cmd/agentscope inspect snapshot baseline.json --json
```

The first model call streams two tool requests in three chunks. The tools square 1 and 2 in parallel. A second, synchronous model call combines the results. The recording contains 13 events.

Both runs return `1,4`. During replay, `model_exec=0 tool_exec=0` confirms that the SDK supplied the recorded results. Your agent loop runs again, including any network calls it makes outside the SDK. The `-reverse` flag changes the scheduling order. Default replay matches calls by identity, so independent branches can run in a different order.

<a id="en-sdk"></a>

### Integrate the SDK into an existing agent

Create a shared `Scope` at startup and call `StartRun` for each request. Your agent controls planning, message history and concurrency. Route model and tool calls through the following methods.

| Operation | SDK method | What to pass or check |
| --- | --- | --- |
| Synchronous model call | `Run.ModelCall` | Use a stable key for each branch and round, such as `planner/step-1`. |
| Streaming model call | `Run.StreamModelCall` | Read to EOF, then call `Result`. Close the stream if you exit early. |
| Tool requested by a model | `Run.ExecuteTool` | Pass the successful model call reference from this run and the original tool declaration. |
| Tool invoked directly by the agent | `Run.ExecuteToolDirect` | Assign a separate tool invocation key. |

Wait for concurrent calls to finish, then pass the outcome your agent actually delivered to `Run.Finish`. For strict replay, record the agent type and version, input, configuration, complete call and run endings, and the final output on success. Set `RunOptions.StrictReplay` during replay to check the start order, outcome and consumption of every recorded call. See the [two-round agent](examples/custom-agent/main.go) and [public API](docs/reference/public-api.md).

#### Runnable examples

| Scenario | Entry point |
| --- | --- |
| Custom models and tools | The [two-round example](examples/custom-agent/) implements `ModelExecutor`, `StreamingModel` and `ToolExecutor`. |
| Product lookup | The [DeepSeek demo](examples/demo/) stores recordings in MySQL. |
| Eino | `go run ./examples/eino -mode live` uses a mock model by default. See the [recording guide](integrations/eino/docs/record-replay.md). |
| OpenTelemetry | `go run ./examples/otel` exercises native Go and Eino instrumentation locally. |
| Persistent tasks | The [Runtime guide](runtime/README.md) covers leases, checkpoints, results and event subscriptions. |

The product demo reads `DEEPSEEK_API_KEY`, optional `DEEPSEEK_MODEL` and `DEEPSEEK_BASE_URL` overrides, and `AGENTSCOPE_MYSQL_DSN` from the environment or a local `.env` file. Live and Record send real model requests and may incur charges. Replay requires the recording database and matching model configuration. Set `AGENTSCOPE_MYSQL_DSN` in the CLI environment and replace `RUN_ID` with the ID printed during recording.

```sh
go run ./examples/demo -mode record
go run ./examples/demo -mode replay -run-id RUN_ID
go run ./cmd/agentscope runs --status succeeded --limit 10
go run ./cmd/agentscope export run RUN_ID --format replay --out run.json
```

<a id="en-analysis"></a>

### Analyze traces and run regression tests

Use `run ID` to read a MySQL recording or `snapshot PATH` to load a local file. Each command below uses a fixture included in the repository.

```sh
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json
go run ./cmd/agentscope eval snapshot testdata/snapshots/sync.json --rules testdata/evaluate/sdk-budget.json
go run ./cmd/agentscope test --suite testdata/regression/suite.json --json
```

The sample suite includes a passing case, a violation and a case with insufficient evidence. Its expected exit code is 1. A successful Diff command exits with 0 even when it finds differences. Check the report’s `Changes` field for details. See the [CLI and rules guide](docs/guides/), [fixtures](testdata/) and [testing guide](docs/testing.md).

Snapshots use format **3.0.0**. Restrict access to raw recordings because they contain requests, arguments and responses. To share a structural summary for troubleshooting, export a diagnostic file from the quickstart recording. Diagnostic files support inspection only.

```sh
go run ./cmd/agentscope export snapshot baseline.json --format diagnostic --out report.json
go run ./cmd/agentscope inspect snapshot report.json
```

<a id="en-runtime"></a>

### Distributed tasks and recovery

```mermaid
flowchart LR
    A["Application submits a task"] --> B["Runtime"]
    B --> C["MySQL task store"]
    D["Worker"] -->|Claim and renew lease| B
    D --> E["Execute agent for this attempt"]
    E --> F["SDK run"]
    F --> G["Recording store"]
    E -->|Save checkpoints and submit results| B
    B -->|Task events over SSE| A
```

A **Task** can span several **Attempts**. A worker claims a task under a time-limited lease and binds a new SDK **Run** when execution starts. To investigate an attempt, call `GET /v1/tasks/{id}/attempts`, find its `run_id`, then run `go run ./cmd/agentscope inspect run RUN_ID`. Point the CLI’s `AGENTSCOPE_MYSQL_DSN` at the worker’s recording database.

| Process | Before startup | Responsibilities |
| --- | --- | --- |
| `cmd/agentscope-runtime` | Set `AGENTSCOPE_RUNTIME_DSN`, `AGENTSCOPE_RUNTIME_TOKENS` and `AGENTSCOPE_WORKER_TOKENS`. Run with `-migrate`. | Accept tasks, manage leases, reclaim expired attempts, store results and deliver events. |
| `cmd/agentscope-worker` | Set `AGENTSCOPE_RECORDING_DSN` and `AGENTSCOPE_WORKER_TOKEN`. Run with `-migrate`. | Register agents, claim tasks, renew leases, record calls and submit results. |

Both migration sets can share a fresh MySQL 8.0 database. When replacing an older development environment, stop the old services, initialize matching task and recording databases, and record new snapshots. See the [storage architecture](docs/architecture/).

After a worker exits, the Runtime checks the remaining attempts and deadline before requeuing work. Use `Execution.Checkpoint()` to save and restore application state. For external writes, reuse a stable idempotency key across attempts and check `Execution.Effects()` for confirmed results. The [Runtime guide](runtime/README.md) includes startup commands, an echo agent and SSE subscriptions.

<a id="en-docs"></a>

### Documentation and source

- [Core types and call flow](docs/reference/core-types.md) · [Public API](docs/reference/public-api.md) · [Documentation index](docs/)
- [Eino integration](integrations/eino/) · [OpenTelemetry traces and metrics](observability/otel/)
- [Execution events](agentscope/event.go) · [Strict replay](agentscope/strict.go) · [Trace projection](trace/projection.go) · [Go testing helpers](agentscopetest/)
- [Task model](runtime/domain/task.go) · [Worker registry](worker/registry.go) · [Checkpoints](worker/checkpoint.go)

## License

[MIT License](LICENSE)
