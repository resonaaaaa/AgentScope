# AgentScope

**AgentScope** 是一套面向 Go Agent 的 **执行录制与离线重放 SDK**、**分布式长任务运行平台（Runtime & Worker）** 以及 **一体化 Web 控制台与可观测平台（Console）**。

无需了解底层存储或调度实现，你可以按需选用其中任意一层：在本地录制并复现一次 Agent 执行、在 CI 中卡住 Prompt 改动和 Token 预算，或者一键拉起带断点续传与监控面板的分布式运行平台。

[30 秒本地体验](#quickstart) · [一键启动完整平台](#docker-compose) · [接入 Go SDK](#sdk) · [CLI 分析与回归](#analysis) · [分布式平台与控制台](#platform) · [文档导航](#docs) · [English](#english)

---

## 你想用 AgentScope 做什么？

| 你的目标 | 推荐入口 |
| --- | --- |
| **本地复现一次偶发的模型/工具故障**（零密钥、零数据库） | [30 秒本地体验](#quickstart) |
| **一键体验完整平台**（任务调度 + Web 控制台 + Grafana 监控/链路） | [Docker Compose 一键部署](#docker-compose) |
| **把现有 Go Agent / Eino 应用接入录制与离线重放** | [接入 Go SDK](#sdk) |
| **在 CI 里检查 Prompt 改动差异、限制调用次数与 Token 预算** | [CLI 分析与回归](#analysis) |
| **在后台可靠执行长任务，支持断点恢复、取消与集群运维** | [分布式平台与控制台](#platform) |

### 全景能力一览

```mermaid
flowchart LR
    Agent["你的 Go Agent / Eino 应用"] --> SDK["AgentScope SDK\n录制 · 离线重放 · OTel 埋点"]
    SDK --> CLI["agentscope CLI\nInspect · Diff · Eval · 回归套件"]

    App["业务系统 / Web Console"] <-->|HTTP & 实时 SSE| Runtime["AgentScope Runtime\n任务调度 · 租约 · 运维管理"]
    Runtime <--> Workers["独立 Worker 池\n执行 Agent · 断点续传 · 副作用防重"]
    Runtime -.异步遥测.-> Obs["OTel · Prometheus · Tempo · Grafana"]
    Workers -.异步遥测.-> Obs
```

---

<a id="quickstart"></a>

## 1. 30 秒本地体验：录制一次，离线无限重放

只需 **Go 1.27**，无需 API Key，也无需 MySQL。在仓库根目录运行：

```sh
# 1. 运行示例 Agent，把模型和工具调用录制成 baseline.json（每次请使用新文件名）
go run ./examples/custom-agent -record baseline.json

# 2. 离线重放同一个 Agent（-reverse 会故意改变并行工具的调度顺序）
go run ./examples/custom-agent -replay baseline.json -reverse

# 3. 检查这份录制的结构摘要
go run ./cmd/agentscope inspect snapshot baseline.json --json
```

你会看到两次运行都返回相同答案 `1,4`，且第二次输出 `model_exec=0 tool_exec=0`——这说明 **Agent 自己的控制循环照常跑了一遍，但所有已接入的模型和工具调用都由 SDK 从本地文件瞬间回放，没有发出任何外部调用**。

- 默认重放按调用身份匹配，允许并发分支以不同顺序执行。
- 如果你需要严格验证调用开始顺序、输入/配置和最终输出完全一致，可在配置中开启 `StrictReplay`。

---

<a id="docker-compose"></a>

## 2. 一键启动完整平台（Docker Compose）

想在不折腾本地环境的情况下，直接通过浏览器体验**任务管理、Worker 池监控/排空、执行探索器（Execution Explorer）以及 Prometheus + Tempo + Grafana 可观测性**，推荐使用内置 Docker Compose 编排（详见 [Docker Compose 部署指南](deploy/compose/README.md)）。

在 `deploy/compose` 目录执行（PowerShell）：

```powershell
# 1. 自动生成随机本地数据库密码与非重叠 API 令牌（不入库）
.\smoke\init-env.ps1

# 2. 一键启动：MySQL + Runtime + 双 Echo Worker + Console + OTel/Prometheus/Tempo/Grafana
docker compose --profile observability up -d --build
```

启动完成后，直接在浏览器打开：
- **AgentScope Console**：`http://127.0.0.1:8088`（令牌查看刚生成的 `deploy/compose/.env`）
- **Grafana 监控面板**：`http://127.0.0.1:3000`（已预置 Prometheus、Tempo 数据源与总览仪表盘）

> 基础模式使用内置 `echo` Agent，**无需任何大模型 API Key**；如需体验真实 DeepSeek 模型与故障接管演示，按 [部署指南](deploy/compose/README.md) 填入密钥并叠加 `compose.full-demo.yaml` 即可。

---

<a id="sdk"></a>

## 3. 在已有 Go 项目中接入 SDK

AgentScope 不接管你的 Agent 框架或循环逻辑。你只需要四步就能接入：

1. 应用启动时创建一个可复用的 `agentscope.Scope`（指定 `Live`、`Record` 或 `Replay` 模式）；
2. 每次请求开始时调用 `scope.StartRun(...)` 创建独立的 `Run`；
3. 把模型调用和工具调用路由到下面 4 个方法；
4. 所有并发调用结束后，调用 `run.Finish(...)` 提交最终业务结果。

| 你想做的操作 | 调用的 SDK 方法 | 使用约定 |
| --- | --- | --- |
| 同步调用大模型 | `Run.ModelCall` | 为该轮/分支传入稳定的调用键（例如 `planner/step-1`） |
| 流式调用大模型 | `Run.StreamModelCall` | 读到 `io.EOF` 后调用 `Result()` 取完整响应；提前退出时关闭流 |
| 执行模型声明的工具 | `Run.ExecuteTool` | 传入当次成功模型调用返回的引用和原始工具声明 |
| 代码主动调用工具 | `Run.ExecuteToolDirect` | 为这次主动调用指定独立的工具键 |

### 按场景直接看可运行示例

| 使用场景 | 推荐入口 |
| --- | --- |
| 接入自定义模型（同步/流式）与并行工具 | [两轮自定义 Agent 示例](examples/custom-agent/README.md)（源码见 [main.go](examples/custom-agent/main.go)） |
| 接入 DeepSeek 并将录制写入 MySQL | [DeepSeek 商品查询示例](examples/demo/)（见下方命令） |
| 接入字节 Eino 框架的 Graph / ToolsNode | [Eino 集成指南](integrations/eino/README.md)（`go run ./examples/eino -mode live` 默认用本地模拟模型） |
| 接入 OpenTelemetry 追踪与指标 | [OpenTelemetry 接入指南](observability/otel/README.md)（`go run ./examples/otel` 本地即跑） |
| 在 `go test` 中写录制与离线重放单测 | [Go 测试辅助包 agentscopetest](agentscopetest/) |

> **运行 DeepSeek + MySQL 示例**：通过环境变量或本地 `.env` 配置 `DEEPSEEK_API_KEY`（可选 `DEEPSEEK_MODEL`、`DEEPSEEK_BASE_URL`）和 `AGENTSCOPE_MYSQL_DSN`。`live`/`record` 会调用真实模型并可能产生费用，`replay` 只需录制库。
> ```sh
> go run ./examples/demo -mode record
> go run ./examples/demo -mode replay -run-id RUN_ID
> go run ./cmd/agentscope runs --status succeeded --limit 10
> go run ./cmd/agentscope export run RUN_ID --format replay --out run.json
> ```

完整接入签名与边界请参考 [公共 API 契约](docs/reference/public-api.md) 与 [核心类型与调用链](docs/reference/core-types.md)。

---

<a id="analysis"></a>

## 4. 离线分析与 CI 回归门禁（CLI）

`cmd/agentscope` 既可以用 `run ID` 查询 MySQL 中的历史录制，也可以用 `snapshot PATH` 离线分析本地快照文件。下面三条命令直接使用仓库内置样本，开箱即跑：

```sh
# 对比两次执行在请求、工具参数、流式分帧和最终输出上的差异（完成比较即返回 0，差异见 Changes）
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json

# 按预算与规则评估单条轨迹（限制模型次数、工具次数、Token 上限等）
go run ./cmd/agentscope eval snapshot testdata/snapshots/sync.json --rules testdata/evaluate/sdk-budget.json

# 批量运行回归套件，适合直接挂进 CI（内置样本含通过/违规/证据不足，预期退出码为 1）
go run ./cmd/agentscope test --suite testdata/regression/suite.json --json
```

### 对外排查时导出脱敏诊断文件

原始快照（格式 **3.0.0**）包含完整请求、参数和响应内容，应按敏感数据控制访问。需要对外分享排查时，可导出仅保留结构摘要的诊断文件：

```sh
go run ./cmd/agentscope export snapshot baseline.json --format diagnostic --out report.json
go run ./cmd/agentscope inspect snapshot report.json
```

更多子命令、规则语法与退出码说明见 [CLI 与评估规则指南](docs/guides/README.md) 和 [样本说明](testdata/README.md)。

---

<a id="platform"></a>

## 5. 分布式运行平台与 Web 控制台

当你的 Agent 需要长时间运行、支持多机并发、进程崩了能自动接管断点续传，或者希望团队通过网页管理任务与集群时，可以直接启用平台层的三个组件：

| 组件 | 帮你解决什么问题 | 完整上手指南 |
| --- | --- | --- |
| **Runtime**（`cmd/agentscope-runtime`） | 接收任务、幂等防重、租约调度、超时回收、实时 SSE 推送与运维管理 API | [Runtime 与 Worker 指南](runtime/README.md) |
| **Worker**（`cmd/agentscope-worker`） | 注册本地 Agent、自动领活续租、写 SDK 录制；为 Agent 提供 `Checkpoint` 断点续传与 `Effects` 副作用防重 | [Runtime 与 Worker 指南](runtime/README.md) |
| **Console**（`console/`） | 独立静态 Web 控制台，提供 **概览、任务管理（含实时日志）、Worker 节点管理/排空、执行探索器、可观测性与设置** 六大页面 | [Console 新手指南](console/README.md) |

- **身份与安全隔离**：Owner（租户任务）、Operator（运维与监控）、Worker（执行节点）三类令牌严格隔离；浏览器端令牌仅驻留内存，刷新或离开页面即清除。
- **零侵入解耦**：不使用 Web 控制台或监控栈时，Go SDK、CLI、Runtime 与 Worker 均完全独立可用。

---

<a id="docs"></a>

## 6. 文档导航

- **新手与部署**：[文档中心](docs/README.md) · [Docker Compose 演示栈](deploy/compose/README.md) · [Runtime 与 Worker 指南](runtime/README.md) · [Console 控制台指南](console/README.md)
- **SDK 与集成**：[公共 API 契约](docs/reference/public-api.md) · [核心类型与调用链](docs/reference/core-types.md) · [Eino 集成](integrations/eino/README.md) · [OpenTelemetry 接入](observability/otel/README.md)
- **CLI 与验证**：[CLI 与评估规则](docs/guides/README.md) · [测试与验证指南](docs/testing.md) · [离线样本说明](testdata/README.md) · [压测协议](test/performance/README.md)
- **架构与契约**：[执行与存储架构](docs/architecture/README.md) · [Console API 契约](console/API.md) · [可观测性指标字典](docs/reference/metrics-dictionary.md)

---

<a id="english"></a>

## English

**AgentScope** is a toolkit and platform for Go agents combining an **execution recording & offline replay SDK**, a **distributed task Runtime & Worker pool**, and a **standalone Web Console & observability stack**.

Use only the layer you need—without digging into internal storage or scheduling details: replay a local agent run deterministically, enforce prompt/budget gates in CI, or spin up the full platform with checkpoints, real-time logs, and Grafana dashboards.

[30s Quickstart](#en-quickstart) · [One-Command Platform (Docker Compose)](#en-compose) · [SDK Integration](#en-sdk) · [CLI Analysis & CI](#en-analysis) · [Distributed Platform & Console](#en-platform) · [Documentation](#en-docs) · [中文](#agentscope)

### Choose Your Starting Point

| Goal | Start Here |
| --- | --- |
| **Reproduce a model or tool failure locally** (no API key or MySQL) | [30-Second Quickstart](#en-quickstart) |
| **Try the full platform** (Runtime + Workers + Web Console + Grafana/Tempo) | [Docker Compose Stack](#en-compose) |
| **Add recording & offline replay to an existing Go / Eino agent** | [SDK Integration](#en-sdk) |
| **Diff prompt changes and enforce call/token budgets in CI** | [CLI Analysis & CI](#en-analysis) |
| **Run long-lived tasks with crash recovery and cluster management** | [Distributed Platform & Console](#en-platform) |

<a id="en-quickstart"></a>

### 1. 30-Second Local Quickstart (Zero Dependencies)

Requires **Go 1.27** only—no API keys or database needed. Run from the repository root:

```sh
# 1. Record a local streaming + parallel-tool agent into baseline.json (use a fresh path each time)
go run ./examples/custom-agent -record baseline.json

# 2. Replay offline in a new process (-reverse changes parallel tool scheduling order)
go run ./examples/custom-agent -replay baseline.json -reverse

# 3. Inspect the recorded structure
go run ./cmd/agentscope inspect snapshot baseline.json --json
```

Both runs return `1,4`, and the replay prints `model_exec=0 tool_exec=0`—confirming your agent loop executed again while the SDK replayed all recorded model and tool calls offline. Enable `StrictReplay` in `RunOptions` when you also want to enforce exact call start order, inputs, and outputs.

<a id="en-compose"></a>

### 2. One-Command Full Platform (Docker Compose)

To launch the complete stack—MySQL, Runtime, two Echo workers, the Web Console, and OTel/Prometheus/Tempo/Grafana—run from `deploy/compose` (see [Docker Compose Guide](deploy/compose/README.md)):

```powershell
.\smoke\init-env.ps1
docker compose --profile observability up -d --build
```

Then open:
- **AgentScope Console**: `http://127.0.0.1:8088` (tokens are generated in `deploy/compose/.env`)
- **Grafana**: `http://127.0.0.1:3000` (pre-wired with Prometheus, Tempo, and the overview dashboard)

The default stack runs the built-in `echo` agent with zero external API keys; layer `compose.full-demo.yaml` with `DEEPSEEK_API_KEY` to run the live Research Agent and failover demo.

<a id="en-sdk"></a>

### 3. Integrate the Go SDK

AgentScope stays out of your agent loop. Create a shared `agentscope.Scope` at startup, start a `Run` per request via `scope.StartRun(...)`, route model/tool calls through the SDK, and finish with `run.Finish(...)`:

| Action | SDK Method | Contract |
| --- | --- | --- |
| Synchronous model call | `Run.ModelCall` | Provide a stable invocation key per branch/step (e.g. `planner/step-1`). |
| Streaming model call | `Run.StreamModelCall` | Read until `io.EOF`, then call `Result()`; close early on exit. |
| Model-requested tool | `Run.ExecuteTool` | Pass the model call reference from this run and the original tool call. |
| Direct tool call | `Run.ExecuteToolDirect` | Assign an independent tool invocation key. |

#### Runnable Examples

| Scenario | Entry Point |
| --- | --- |
| Custom sync/streaming models & parallel tools | [Custom Agent Example](examples/custom-agent/README.md) ([main.go](examples/custom-agent/main.go)) |
| DeepSeek + MySQL recording & replay | [DeepSeek Demo](examples/demo/) |
| ByteDance Eino Graph / ToolsNode integration | [Eino Integration Guide](integrations/eino/README.md) (`go run ./examples/eino -mode live`) |
| OpenTelemetry traces & metrics | [OpenTelemetry Guide](observability/otel/README.md) (`go run ./examples/otel`) |
| Go unit tests with record/replay helpers | [agentscopetest](agentscopetest/) |

> **DeepSeek + MySQL demo**: set `DEEPSEEK_API_KEY` (optional `DEEPSEEK_MODEL`, `DEEPSEEK_BASE_URL`) and `AGENTSCOPE_MYSQL_DSN` in your environment or local `.env`. Live/Record incur real model calls; Replay reads from MySQL.
> ```sh
> go run ./examples/demo -mode record
> go run ./examples/demo -mode replay -run-id RUN_ID
> go run ./cmd/agentscope runs --status succeeded --limit 10
> go run ./cmd/agentscope export run RUN_ID --format replay --out run.json
> ```

See the [Public API](docs/reference/public-api.md) and [Core Types & Call Flow](docs/reference/core-types.md) for full contracts.

<a id="en-analysis"></a>

### 4. Offline Analysis & CI Regression (CLI)

Use `run ID` to query MySQL or `snapshot PATH` to analyze local files. These commands run offline against included fixtures:

```sh
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json
go run ./cmd/agentscope eval snapshot testdata/snapshots/sync.json --rules testdata/evaluate/sdk-budget.json
go run ./cmd/agentscope test --suite testdata/regression/suite.json --json
```

The sample suite exits with `1` (covering pass, budget/rule violation, and insufficient evidence). `diff` exits with `0` on successful comparison—inspect `Changes` for differences.

Snapshots use format **3.0.0** and contain raw payloads; export a redacted diagnostic summary before sharing externally:

```sh
go run ./cmd/agentscope export snapshot baseline.json --format diagnostic --out report.json
go run ./cmd/agentscope inspect snapshot report.json
```

See the [CLI & Rules Guide](docs/guides/README.md) and [Fixtures Guide](testdata/README.md).

<a id="en-platform"></a>

### 5. Distributed Platform & Web Console

| Component | What It Provides | Guide |
| --- | --- | --- |
| **Runtime** (`cmd/agentscope-runtime`) | Task submission, idempotency, lease scheduling, expiration recovery, SSE streaming, and operator APIs | [Runtime & Worker Guide](runtime/README.md) |
| **Worker** (`cmd/agentscope-worker`) | Agent registration, lease renewal, SDK recording, `Execution.Checkpoint()` state recovery, and `Execution.Effects()` deduplication | [Runtime & Worker Guide](runtime/README.md) |
| **Console** (`console/`) | Standalone static Web UI covering **Overview, Tasks (with live SSE), Workers (with remote drain), Execution Explorer, Observability, and Settings** | [Console Guide](console/README.md) |

Owner, Operator, and Worker tokens are strictly isolated; browser tokens stay in page memory only. Each layer is decoupled—Go SDK, CLI, and Runtime work independently without Node.js or the observability stack.

<a id="en-docs"></a>

### 6. Documentation

- **Getting Started & Deployment**: [Docs Index](docs/README.md) · [Docker Compose Guide](deploy/compose/README.md) · [Runtime & Worker Guide](runtime/README.md) · [Console Guide](console/README.md)
- **SDK & Integrations**: [Public API](docs/reference/public-api.md) · [Core Types](docs/reference/core-types.md) · [Eino Integration](integrations/eino/README.md) · [OpenTelemetry](observability/otel/README.md)
- **CLI & Verification**: [CLI & Rules Guide](docs/guides/README.md) · [Testing Guide](docs/testing.md) · [Fixtures](testdata/README.md) · [Performance Protocol](test/performance/README.md)
- **Architecture & Contracts**: [Execution & Storage Architecture](docs/architecture/README.md) · [Console API Contract](console/API.md) · [Metrics Dictionary](docs/reference/metrics-dictionary.md)

## License

[MIT License](LICENSE)
