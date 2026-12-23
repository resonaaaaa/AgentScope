# AgentScope

[M4.4 Runtime 与 Worker](runtime/README.md) · 支持 Agent 执行、SDK 记录、持久化快照和跨进程恢复。

**面向 Go Agent 开发者的执行调试与离线重放平台 | Execution Debugging & Deterministic Replay Platform for Go Agents**

[中文](#中文文档) | [English](#english-documentation)

---

<a id="中文文档"></a>

## Go SDK 快速开始

用 Go 1.27 执行 `go run ./examples/custom-agent -record baseline.json`，然后执行 `go run ./examples/custom-agent -replay baseline.json -reverse`。两次回答均为 `1,4`，第二次的模型和工具执行次数均为零。使用尚不存在的文件名，默认无需外部服务。

[接入自有客户端](examples/custom-agent/) · [公共 API 和版本](docs/reference/public-api.md) · [M3 验收报告](docs/acceptance/M3验收报告.md)

## 1. AgentScope 是什么

AgentScope 是一个面向 **Go Agent 开发者**的执行调试与回归测试平台，工作流涵盖 **Record → Replay → Inspect → Diff → Evaluate → Regression**。

它不要求开发者重写或迁移到特定的 Agent 框架，而是保留用户原有的 Agent Loop，通过在 `Model` 与 `ToolExecutor` 接口边界接入装饰器与适配器，提供：

- **Live**：直接调用真实模型与工具执行。
- **Record**：在调用边界以 fail-closed 方式将运行元数据与有序交互事件持久化至 MySQL 8.0。
- **Replay**：在断网或无真实凭证的离线环境中，按语义严格校验历史请求、返回历史响应或历史错误，并在越界触达真实入口时通过 Tripwire 立即阻断。

`examples/demo` 演示现有 Agent 如何接入录制与重放。`cmd/agentscope` 提供 `runs`、`inspect`、`export`、`diff`、`eval` 和 `test` 六个子命令。Go 测试可用 `agentscopetest` 驱动当前 Agent 执行严格重放或录制回归。 [核心接口](docs/design/core-types.md) · [文档索引](docs/README.md) · [离线样本](testdata/README.md)

升级后两个完整示例分别位于 `examples/demo` 和 `examples/eino`。SDK 历史可通过 `inspect sdk-snapshot` 或 `inspect sdk-run` 检查。显式选择来源避免同 ID 混读。参见[预算与混合回归命令](docs/guides/README.md)和[存储所有权](docs/architecture/README.md)。

### 无凭据体验 Eino Graph

在仓库根目录运行以下命令。默认模型和工具在本地执行，无需 MySQL。录制与回放步骤见 [Eino 指南](integrations/eino/docs/record-replay.md)。

```sh
go run ./examples/eino -mode live
```

下文的商品 Demo 使用顺序录制和 v1 快照。Eino Demo 使用 SDK v2 快照，回放时请沿用对应的 Demo。

---

## 2. 为什么要做 Recording 和 Replay

调试生产级 Agent 的核心痛点在于**不可复现性**与**试错成本**：

1. **模型非确定性与状态污染**：大模型输出具有随机性，且工具调用往往依赖外部状态，线下很难精准复现线上某一次故障执行路径。
2. **调试成本高且依赖真实环境**：每次单步排查或修改代码后重新调用真实 LLM 和外部服务，不仅耗时、产生额外 Token 费用，还可能造成重复外部副作用。
3. **仅按“调用序号”重放并不可靠**：如果代码或 Prompt 改动导致消息历史、工具定义、模型参数或工具入参发生变化，简单按顺序返回缓存会掩盖真实的逻辑偏离。

AgentScope 通过 **边界录制 + 严格语义匹配（Matcher）+ Tripwire 阻断** 解决上述问题：

- **可追溯**：每次调用拆分为成对的 `Started` / `Finished` 不可变事件（含 `payload_bytes` 原始字节防 MySQL JSON 精度改写），完整记录请求、响应、错误语义与顺序。
- **严格离线**：Replay 阶段以 `ReplayModel` 和 `ReplayToolExecutor` 替换真实依赖，逐次比对模型参数、工具定义、消息历史与 JSON 语义参数；一旦出现偏离立即停在首个出错位置并输出脱敏摘要，同时验证结束时所有录制事件均已消费完。
- **安全边界**：API Key 等凭证不落盘、不进入诊断输出；`TripwireRoundTripper` 与 `TripwireToolExecutor` 确保未经过重放适配器的真实调用路径会被立即拦截。

> **覆盖边界说明**：确定性录制与重放仅保证经过 `agentscope.Model` 与 `agentscope.ToolExecutor` 边界的交互；Agent 内部自行读取系统时间、随机数、本地文件或未拦截的外部数据库仍可能导致重放偏离。

---

## 3. Demo 执行与录制架构

```mermaid
flowchart LR
    CLI["examples/demo<br/>-mode=live | record | replay"] --> Agent["internal/demoagent<br/>自定义 Agent Loop"]

    Agent -->|Model 接口| MSwitch{"模式装配"}
    Agent -->|ToolRegistry| TSwitch{"工具装配"}

    MSwitch -->|live| DS["provider/deepseek<br/>DeepSeek Adapter"]
    MSwitch -->|record| RM["recording.RecordingModel"] --> DS
    MSwitch -->|replay| RPM["replay.ReplayModel"]

    TSwitch -->|live| Tools["internal/demotools<br/>get_product_info / get_inventory"]
    TSwitch -->|record| RT["recording.RecordingToolExecutor"] --> Tools
    TSwitch -->|replay| RPT["replay.ReplayToolExecutor"]

    RM -->|StartRun / Append / FinishRun| MySQL[("MySQL 8.0<br/>runs / execution_events / schema_migrations")]
    RT -->|Append| MySQL
    MySQL -->|Snapshot| Session["replay.Session + Matcher"]
    Session --> RPM
    Session --> RPT

    TW["replay.Tripwire<br/>TripwireRoundTripper / TripwireToolExecutor"] -.->|Replay 守卫真实入口| DS
    TW -.->|阻断越界调用| Tools
```

---

## 4. 项目目录结构

```text
AgentScope/
├── agentscope/                 # 核心领域层：Message、Model、ToolRegistry、SemanticError
├── agentscopetest/             # Go 测试中的严格重放、内存录制与断言
├── trace/                      # 两版历史的只读投影
├── analysis/                   # Inspect、Diff、Evaluate 新入口
├── storage/                    # memory、mysql、query
├── cmd/agentscope/             # 查询、检查、导出、对比、评估及回归套件 CLI
├── examples/demo/              # CLI 示例入口（live / record / replay 三种模式）
├── examples/eino/              # 多轮流式 Graph 示例
├── integrations/eino/          # 独立模块、文档与示例
├── experiments/eino-spike/     # Eino 契约实验归档
├── diff/                       # 轨迹对齐、字段比较及结构化报告
├── evaluate/                   # 确定性规则编译与评估
├── inspect/                    # 从 Snapshot 聚合 Trace 与 Step
├── docs/
│   ├── 产品定位.md              # 产品蓝图与版本规划
│   ├── testing.md              # 测试分层、环境配置与 CI 说明
│   ├── design/
│   │   ├── core-types.md       # 已实现核心类型与各层实现参考
│   │   ├── M1架构指导.md        # M1 架构指导
│   │   ├── M1设计草案.md        # M1 实施设计
│   │   ├── M2设计草案.md        # M2 实施设计
│   │   ├── M3架构指导.md        # 历史架构指导入口
│   │   └── M3设计草案.md        # SDK 与 Eino 集成
│   └── milestones/
│       └── 里程碑一-核心录制与离线重放.md
├── internal/
│   ├── demoagent/              # 示例自定义 Agent Loop（顺序工具调用、步数与超时控制）
│   ├── demotools/              # 示例本地只读工具（get_product_info、get_inventory）
│   └── storage/mysql/          # MySQL Recorder、一致性 Snapshot、单次调用重试与 golang-migrate 封装
├── migrations/                 # 旧嵌入入口，SQL 位于 storage/mysql/migrations
├── provider/deepseek/          # DeepSeek 同步与流式适配
├── recording/                  # Recorder 接口、InMemoryRecorder、RecordRun 与边界装饰器
├── regression/                 # Suite 配置、Case 执行及结果汇总
├── replay/                     # Session、JSON 语义 Matcher、ReplayModel/Tool、ReplayRun、Tripwire
├── runquery/                   # Run 列表筛选与分页契约
├── snapshotfile/               # Replay Snapshot 与 Diagnostic Export
├── test/integration/           # 真实 MySQL + 本地模拟 DeepSeek + Live E2E 集成测试
├── testdata/                    # 合成快照、规则和 Suite 样本
├── .github/workflows/ci.yml    # GitHub Actions CI（unit + mysql-integration）
├── .env.example                # 环境变量配置模板
├── go.mod
├── LICENSE
└── README.md
```

---

## 5. 环境配置

### 前置依赖

- **Go**：1.27+（参见 [go.mod](go.mod)）
- **MySQL 8.0**：商品 Demo 的 `record`、`replay` 模式与 MySQL 集成测试需要（`live` 模式不需要）

### 环境变量

复制模板并按需修改：

```bash
cp .env.example .env
```

| 变量名 | 用途 | 适用范围 |
| --- | --- | --- |
| `DEEPSEEK_API_KEY` | DeepSeek API 密钥 | `examples/demo` 的 `live`/`record` 模式及 Live E2E 测试（**`replay` 模式不需要**） |
| `DEEPSEEK_MODEL` | 模型名称（默认 `deepseek-flash`） | `examples/demo` 三种模式及 Live E2E |
| `DEEPSEEK_BASE_URL` | 可选 HTTPS 根地址（默认 `https://api.deepseek.com`） | `live`/`record` 与 Live E2E |
| `AGENTSCOPE_MYSQL_DSN` | Demo 使用的 MySQL DSN（如 `user:pass@tcp(127.0.0.1:3306)/agentscope`） | `examples/demo` 的 `record`/`replay` 模式（**`record` 会自动执行 `MigrateUp`，请勿连接生产库**） |
| `AGENTSCOPE_MYSQL_TEST_DSN` | 集成测试专用 MySQL 测试库 DSN（需通过终端环境变量导出） | `./internal/storage/mysql`（要求空库）与 `./test/integration` |
| `AGENTSCOPE_LIVE_E2E` | 设为 `1` 时启用真实 DeepSeek API E2E 测试 | `./test/integration`（`TestLiveDeepSeekRecordReplay`） |

快速启动本地 MySQL 8.0 测试容器（与 CI 一致）：

```bash
docker run --rm -d --name agentscope-mysql-test \
  -e MYSQL_ROOT_PASSWORD=local-test-root \
  -e MYSQL_DATABASE=agentscope_integration \
  -e MYSQL_USER=agentscope_test \
  -e MYSQL_PASSWORD=local-test-password \
  -p 3306:3306 \
  mysql:8.0
```

---

## 6. 如何运行 Demo

`examples/demo` 提供商品信息助手示例，内置两个本地只读工具：`get_product_info`（查询商品名称、价格、币种）与 `get_inventory`（查询库存数量），示例商品为 `P1001` 与 `P1002`。

`-mode` 可选 `live`、`record`（默认）或 `replay`。回放时用 `-run-id` 指定历史记录，问题文本放在选项之后。以下命令使用默认问题并写入 MySQL。

```bash
go run ./examples/demo
```

- **数据库迁移**：在 `record` 模式下，`examples/demo` 会自动调用基于 `golang-migrate` 的 `MigrateUp` 初始化 `runs`、`execution_events` 与 `schema_migrations` 表；`replay` 模式以只读方式打开快照，不执行迁移。
- **输出说明**：`record` 模式结束时会输出 Agent 回答以及 `Run ID: run-...`（即使 Agent 自身执行失败，只要已建档也会输出 `Run ID`，方便后续直接重放或排查）。

---

## 7. 如何执行测试

### 单元测试与静态检查

```bash
go vet ./... ./integrations/eino/... ./examples/eino/...
go test -count=1 ./... ./integrations/eino/... ./examples/eino/...
```

> 未设置 `AGENTSCOPE_MYSQL_TEST_DSN` 和 `AGENTSCOPE_LIVE_E2E=1` 时，依赖真实 MySQL 或真实 DeepSeek API 的测试会自动 `SKIP`。

### 真实 MySQL 集成测试

> **注意**：`TestMySQLRecorder` 要求 `AGENTSCOPE_MYSQL_TEST_DSN` 指向**空库**（运行结束会自动回滚并清理所有测试表），因此先跑 `./internal/storage/mysql`，再跑 `./test/integration`。

Linux / macOS (Bash)：

```bash
export AGENTSCOPE_MYSQL_TEST_DSN="agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration"
go test -v -count=1 ./internal/storage/mysql
go test -v -count=1 ./test/integration -run '^TestMySQL(RecordReplay|ListRuns)$'
go test -v -count=1 ./cmd/agentscope -run '^TestMySQLCLI$'
```

Windows (PowerShell)：

```powershell
$env:AGENTSCOPE_MYSQL_TEST_DSN = "agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration"
go test -v -count=1 ./internal/storage/mysql
go test -v -count=1 ./test/integration -run '^TestMySQL(RecordReplay|ListRuns)$'
go test -v -count=1 ./cmd/agentscope -run '^TestMySQLCLI$'
```

### 门控真实 DeepSeek E2E 测试（按需手动执行）

```bash
export AGENTSCOPE_LIVE_E2E=1
export DEEPSEEK_API_KEY="your-deepseek-api-key"
export AGENTSCOPE_MYSQL_TEST_DSN="agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration"
go test -v -count=1 ./test/integration -run '^TestLiveDeepSeekRecordReplay$'
```

---

## 8. Live / Record / Replay 使用示例

### Live 模式（直接调用真实模型与工具，不写库）

```bash
go run ./examples/demo -mode=live "P1001 的价格和库存分别是多少？"
```

### Record 模式（调用真实模型并持久化完整轨迹到 MySQL）

```bash
go run ./examples/demo -mode=record "P1001 的价格是多少？"
# 示例输出：
# 商品 P1001（Mechanical Keyboard）的价格为 79.99 USD。
# Run ID: run-1a2b3c4d5e6f...
```

### Replay 模式（断网 / 无需 `DEEPSEEK_API_KEY` 严格离线重放）

```bash
# 1. 使用录制时的原始输入严格重放（默认自动沿用历史 Run.Input）
go run ./examples/demo -mode=replay -run-id=run-1a2b3c4d5e6f...

# 2. 故意修改输入，演示输入偏离诊断（报告 replay input_mismatch）
go run ./examples/demo -mode=replay -run-id=run-1a2b3c4d5e6f... "P1002 的价格是多少？"

# 3. 故意修改模型配置，演示配置偏离诊断（报告 replay config_mismatch）
DEEPSEEK_MODEL=deepseek-chat go run ./examples/demo -mode=replay -run-id=run-1a2b3c4d5e6f...
```

---

## 9. 查询、检查和导出历史 Run

读取数据库的命令使用 `AGENTSCOPE_MYSQL_DSN`。文件检查模式可以离线读取 Replay Snapshot 或 Diagnostic Export。

```bash
go run ./cmd/agentscope runs --status succeeded --limit 20 --json
go run ./cmd/agentscope inspect run RUN_ID --json
go run ./cmd/agentscope inspect snapshot testdata/snapshots/snapshot-v1.json
go run ./cmd/agentscope export run RUN_ID --format replay
go run ./cmd/agentscope export run RUN_ID --format diagnostic --max-text-bytes 1024
```

Replay Snapshot 保留原始业务数据，默认导出到 Git 忽略的 `.agentscope/snapshots/`。诊断文件用于分享和检查，支持按字段脱敏及截断。分享前根据业务数据选择脱敏策略。 [导出与快照契约](docs/design/core-types.md)

## 10. 比较两条历史轨迹

```bash
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json --json
go run ./cmd/agentscope diff run BASELINE_ID snapshot testdata/diff/diff-candidate.json
```

两侧各自选择 Run 或原始快照。样本重现了工具参数变化及候选录制中断，报告给出首个已确认的执行分歧和观测缺口。比较成功时退出码为 `0`，即使发现差异。文本默认折叠未变化的步骤，`--show-unchanged` 可以展开，JSON 始终保留完整对齐。

## 11. 评估一条历史轨迹

`eval` 从原始 Replay Snapshot 或 MySQL 读取一次 Run，按配置顺序检查全部规则。离线示例只读取仓库中的合成数据，无需模型密钥和数据库。

```bash
go run ./cmd/agentscope eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-pass.json
go run ./cmd/agentscope eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-fail.json --json
```

第一组 6 条规则全部通过。第二组增加了总用量上限 100 Tokens。基线只报告了 12 Tokens，第 4 步缺少 Usage，因此无法确认整次运行在预算内。报告会给出 `insufficient_evidence` 和原始事件序号 8。已有证据确认违规时，原因是 `assertion_failed`。

数据库入口为 `agentscope eval run RUN_ID --rules rules.json`，使用 `AGENTSCOPE_MYSQL_DSN`。规则文件的版本为 `1.0.0`，支持 Run 结果、工具调用和用量预算共 12 种规则。参数见[第 9.8 节](docs/design/M2设计草案.md)和[配置样本](testdata/evaluate/eval-rules-fail.json)。Diagnostic Export 可能已脱敏或截断，只能用于检查。

在 CI 中直接调用 `go build -o agentscope-cli.exe ./cmd/agentscope` 生成的程序，以保留原始退出码。`0` 表示全部通过，`1` 表示已有完整报告且至少一条规则未通过，`2` 表示参数或配置有误，`3` 表示读取、执行或报告写入失败。

---

## 12. 执行回归测试集

```bash
go build -o agentscope-cli.exe ./cmd/agentscope
./agentscope-cli.exe test --suite testdata/regression/suite.json --json
```

Windows PowerShell 使用 `.\agentscope-cli.exe`。样本包含两个 Case，基线通过，候选在 Sequence 4 的实际工具入参检查失败，退出码为 `1`。将配置复制到同一目录并只保留 `complete-baseline`，可以验证退出码 `0`。 [Suite 样本](testdata/regression/suite.json)

Suite 使用独立的 `schema_version: "1.0.0"`。每个 Case 通过 `rule_set` 引用 `rule_sets` 中的一份版本化 Eval 配置。`candidate` 与可选的 `baseline` 各自选择数据库 Run 或 Replay Snapshot。快照相对路径以 Suite 文件所在目录为准。CLI 按顺序检查所有 Case。候选已经生成评估结果时，即使基线读取或比较失败，报告也会保留该结果。可选 Diff 的差异用于定位原因，规则决定业务结论。

| 退出码 | Suite 结果 |
| --- | --- |
| `0` | 全部 Case 通过。 |
| `1` | 报告已完整输出，至少一案规则未通过。 |
| `2` | 参数、Suite 配置或所需数据库配置非法。 |
| `3` | 读取、执行或报告写入失败。若同时有规则失败，仍返回 `3`。 |

### 在 Go 测试中驱动 Agent

- `agentscopetest.ReplayCase` 使用当前 Agent、配置与工具定义做严格重放，规则使用原快照中的证据。离线测试无需模型密钥、MySQL 或外部网络。
- `agentscopetest.RecordCase` 使用注入的模型和工具生成新的内存录制，返回原始快照与评估结果。默认受控测试使用本地 TLS 服务，无需真实模型或 MySQL。
- `TestLiveProviderRegression` 默认跳过。需要真实模型验收时，设置 `AGENTSCOPE_LIVE_E2E=1`、`DEEPSEEK_API_KEY` 和 `DEEPSEEK_MODEL`，再执行该测试。此入口使用内存录制，单案最多两次模型调用。 [可运行的 Go 示例与门控命令](test/integration/README.md#m24-回归测试)

```bash
go test -v -count=1 ./agentscopetest -run '^TestStrictReplay$'
go test -v -count=1 ./test/integration -run '^TestControlledProviderRegression$'
```

---

<a id="english-documentation"></a>

## 1. What Is AgentScope

AgentScope is an execution debugging and regression platform for **Go Agent developers**. Its workflow covers **Record → Replay → Inspect → Diff → Evaluate → Regression**.

Instead of forcing you to rewrite your Agent onto a proprietary loop, AgentScope wraps your existing `Model` and `ToolExecutor` boundaries and provides three execution modes:

- **Live**: Invokes the real LLM provider and real tools directly.
- **Record**: Captures run metadata and ordered boundary events into MySQL 8.0 with fail-closed durability.
- **Replay**: Reproduces a recorded execution strictly offline—without network access or API keys—by semantically matching every model/tool request, restoring historical responses or errors, and blocking unintended real calls with Tripwires.

`examples/demo` shows how to record and replay an Agent. `cmd/agentscope` provides `runs`, `inspect`, `export`, `diff`, `eval`, and `test`. In Go tests, `agentscopetest` runs the current Agent against a recording or captures a fresh run for evaluation. [Core types](docs/design/core-types.md) · [Documentation](docs/README.md) · [Offline fixtures](testdata/README.md)

### Try an Eino Graph without credentials

Run this command from the repository root. The default model and tools run locally without MySQL. See the [Eino guide](integrations/eino/docs/record-replay.md) for recording and replay.

```sh
go run ./examples/eino -mode live
```

The product demo below uses sequential recording and v1 snapshots. The Eino demo uses SDK v2 snapshots. Replay each recording with the corresponding demo.

---

## 2. Why Recording and Replay

Debugging production Agents is difficult because of **non-determinism** and **high iteration cost**:

1. **Non-deterministic LLM & external state**: Model responses vary across runs and tools depend on mutable external state, making rare multi-step failures hard to reproduce.
2. **Expensive debugging cycles**: Re-running live LLM calls on every code tweak wastes time and tokens and risks repeating external side effects.
3. **Sequence-only caching is fragile**: If a code or prompt change alters message history, tool schemas, model parameters, or tool arguments, blindly returning cached responses hides real behavioral regressions.

AgentScope solves this through **Boundary Recording + Semantic Matching + Tripwires**:

- **Immutable Boundary Audit**: Every model/tool invocation writes paired `Started` and `Finished` events (storing raw `payload_bytes` alongside MySQL JSON to preserve exact numeric formatting).
- **Strict Offline Verification**: `ReplayModel` and `ReplayToolExecutor` replace live dependencies, semantically compare parameters, tool definitions, message histories, and JSON arguments (reporting redacted summaries on the first mismatch), restore recorded errors via `RecordedCallError`, and verify all recorded events are exhausted upon completion.
- **Defense-in-Depth**: Credentials never enter recordings or diagnostics; `TripwireRoundTripper` and `TripwireToolExecutor` immediately abort any code path that attempts to bypass replay adapters.

> **Scope Limitation**: Deterministic replay applies strictly to interactions crossing `agentscope.Model` and `agentscope.ToolExecutor`. Direct unguarded calls to system time, randomness, local files, or databases inside an Agent loop are outside M1 interception guarantees.

---

## 3. Demo Execution and Recording Architecture

```mermaid
flowchart LR
    CLI["examples/demo<br/>-mode=live | record | replay"] --> Agent["internal/demoagent<br/>Custom Agent Loop"]

    Agent -->|Model Interface| MSwitch{"Mode Assembly"}
    Agent -->|ToolRegistry| TSwitch{"Tool Assembly"}

    MSwitch -->|live| DS["provider/deepseek<br/>DeepSeek Adapter"]
    MSwitch -->|record| RM["recording.RecordingModel"] --> DS
    MSwitch -->|replay| RPM["replay.ReplayModel"]

    TSwitch -->|live| Tools["internal/demotools<br/>get_product_info / get_inventory"]
    TSwitch -->|record| RT["recording.RecordingToolExecutor"] --> Tools
    TSwitch -->|replay| RPT["replay.ReplayToolExecutor"]

    RM -->|StartRun / Append / FinishRun| MySQL[("MySQL 8.0<br/>runs / execution_events / schema_migrations")]
    RT -->|Append| MySQL
    MySQL -->|Snapshot| Session["replay.Session + Matcher"]
    Session --> RPM
    Session --> RPT

    TW["replay.Tripwire<br/>TripwireRoundTripper / TripwireToolExecutor"] -.->|Guards real entries| DS
    TW -.->|Blocks bypasses| Tools
```

---

## 4. Directory Structure

```text
AgentScope/
├── agentscope/                 # Core domain types: Message, Model, ToolRegistry, SemanticError
├── agentscopetest/             # Strict replay, in-memory recording, and Go test assertions
├── trace/                      # 两版历史的只读投影
├── analysis/                   # Inspect、Diff、Evaluate 新入口
├── storage/                    # memory、mysql、query
├── cmd/agentscope/             # Query, inspect, export, diff, eval, and suite commands
├── examples/demo/              # CLI entrypoint supporting live / record / replay modes
├── examples/eino/              # Multi-turn streaming Graph demo
├── integrations/eino/          # Standalone module, docs and examples
├── experiments/eino-spike/     # Archived Eino experiments
├── diff/                       # Trace alignment, field comparison, and reports
├── evaluate/                   # Deterministic rule compilation and evaluation
├── inspect/                    # Snapshot-to-Trace aggregation
├── docs/
│   ├── 产品定位.md              # Product vision & roadmap
│   ├── testing.md              # Test layers, environment setup & CI strategy
│   ├── design/
│   │   ├── core-types.md       # Implemented core types & layer reference
│   │   ├── M1架构指导.md        # M1 architecture guide
│   │   ├── M1设计草案.md        # M1 implementation design
│   │   ├── M2设计草案.md        # M2 implementation design
│   │   ├── M3架构指导.md        # Historical architecture redirect
│   │   └── M3设计草案.md        # SDK and Eino integration
│   └── milestones/
│       └── 里程碑一-核心录制与离线重放.md
├── internal/
│   ├── demoagent/              # Sample custom Agent loop (sequential tool calls, loop & timeout limits)
│   ├── demotools/              # Sample read-only local tools (get_product_info, get_inventory)
│   └── storage/mysql/          # MySQL Recorder, Snapshot validation, retry confirmation & golang-migrate
├── storage/mysql/migrations/                 # Recording, query index and SDK migrations (001–003)
├── provider/deepseek/          # Synchronous and streaming DeepSeek adapter
├── recording/                  # Recorder interface, InMemoryRecorder, RecordRun & decorators
├── regression/                 # Suite configuration, case execution, and summaries
├── replay/                     # Session, semantic JSON Matcher, ReplayModel/Tool, ReplayRun, Tripwire
├── runquery/                   # Run filters and pagination
├── snapshotfile/               # Replay Snapshot and Diagnostic Export
├── test/integration/           # Real MySQL + local TLS mock DeepSeek + gated Live E2E tests
├── testdata/                    # Synthetic snapshots, rules, and suite fixtures
├── .github/workflows/ci.yml    # GitHub Actions CI (unit + mysql-integration)
├── .env.example                # Environment variable template
├── go.mod
├── LICENSE
└── README.md
```

---

## 5. Environment Configuration

### Prerequisites

- **Go**: 1.27+ (see [go.mod](go.mod))
- **MySQL 8.0**: Required for the product demo’s `record` / `replay` modes and MySQL integration tests (not needed for `live` mode)

### Environment Variables

Copy the template and fill in your local values:

```bash
cp .env.example .env
```

| Variable | Purpose | Scope |
| --- | --- | --- |
| `DEEPSEEK_API_KEY` | DeepSeek API key | `examples/demo` `live`/`record` modes & Live E2E (**not required for `replay`**) |
| `DEEPSEEK_MODEL` | Model name (default: `deepseek-flash`) | `examples/demo` all modes & Live E2E |
| `DEEPSEEK_BASE_URL` | Optional HTTPS base URL (default: `https://api.deepseek.com`) | `live`/`record` & Live E2E |
| `AGENTSCOPE_MYSQL_DSN` | MySQL DSN for Demo (e.g., `user:pass@tcp(127.0.0.1:3306)/agentscope`) | `examples/demo` `record`/`replay` (**`record` runs `MigrateUp` automatically; do not use production DBs**) |
| `AGENTSCOPE_MYSQL_TEST_DSN` | Dedicated MySQL DSN for tests (export in shell; not read from `.env`) | `./internal/storage/mysql` (expects empty DB) & `./test/integration` |
| `AGENTSCOPE_LIVE_E2E` | Set to `1` to enable real DeepSeek API E2E test | `./test/integration` (`TestLiveDeepSeekRecordReplay`) |

Start a local MySQL 8.0 container (matching CI):

```bash
docker run --rm -d --name agentscope-mysql-test \
  -e MYSQL_ROOT_PASSWORD=local-test-root \
  -e MYSQL_DATABASE=agentscope_integration \
  -e MYSQL_USER=agentscope_test \
  -e MYSQL_PASSWORD=local-test-password \
  -p 3306:3306 \
  mysql:8.0
```

---

## 6. Running the Demo

`examples/demo` runs a product assistant backed by two local read-only tools (`get_product_info` and `get_inventory`) with sample catalog items `P1001` and `P1002`.

Set `-mode` to `live`, `record` (the default), or `replay`. For replay, specify the recorded ID with `-run-id`. Place the optional prompt after the flags. The following command records the default prompt in MySQL.

```bash
go run ./examples/demo
```

- **Auto-migration**: In `record` mode, `examples/demo` runs `MigrateUp` (powered by `golang-migrate`) to apply embedded `storage/mysql/migrations/*.up.sql`. In `replay` mode, it opens a read-only snapshot without modifying the schema.
- **Output**: `record` mode prints the final answer and `Run ID: run-...` (even if the Agent itself fails after `StartRun`, the `Run ID` is printed so the failed execution can be inspected or replayed).

---

## 7. Running Tests

### Unit Tests & Static Checks

```bash
go vet ./... ./integrations/eino/... ./examples/eino/...
go test -count=1 ./... ./integrations/eino/... ./examples/eino/...
```

> Tests requiring `AGENTSCOPE_MYSQL_TEST_DSN` or `AGENTSCOPE_LIVE_E2E=1` automatically `SKIP` when those environment variables are unset.

### Real MySQL Integration Tests

> **Note**: `TestMySQLRecorder` asserts an **empty** database on startup and cleans up its tables on exit, so run `./internal/storage/mysql` before `./test/integration`.

Linux / macOS (Bash):

```bash
export AGENTSCOPE_MYSQL_TEST_DSN="agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration"
go test -v -count=1 ./internal/storage/mysql
go test -v -count=1 ./test/integration -run '^TestMySQL(RecordReplay|ListRuns)$'
go test -v -count=1 ./cmd/agentscope -run '^TestMySQLCLI$'
```

Windows (PowerShell):

```powershell
$env:AGENTSCOPE_MYSQL_TEST_DSN = "agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration"
go test -v -count=1 ./internal/storage/mysql
go test -v -count=1 ./test/integration -run '^TestMySQL(RecordReplay|ListRuns)$'
go test -v -count=1 ./cmd/agentscope -run '^TestMySQLCLI$'
```

### Gated Live DeepSeek E2E Test

```bash
export AGENTSCOPE_LIVE_E2E=1
export DEEPSEEK_API_KEY="your-deepseek-api-key"
export AGENTSCOPE_MYSQL_TEST_DSN="agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration"
go test -v -count=1 ./test/integration -run '^TestLiveDeepSeekRecordReplay$'
```

---

## 8. Live / Record / Replay Examples

### Live Mode (real model & tools, no database)

```bash
go run ./examples/demo -mode=live "What is the price and stock of P1001?"
```

### Record Mode (real model & tools, persisted to MySQL)

```bash
go run ./examples/demo -mode=record "What is the price of P1001?"
# Example output:
# Mechanical Keyboard (P1001) costs 79.99 USD.
# Run ID: run-1a2b3c4d5e6f...
```

### Replay Mode (strict offline replay without `DEEPSEEK_API_KEY`)

```bash
# 1. Replay using the recorded historical input (default when no prompt is passed)
go run ./examples/demo -mode=replay -run-id=run-1a2b3c4d5e6f...

# 2. Override input to demonstrate mismatch diagnostics (reports replay input_mismatch)
go run ./examples/demo -mode=replay -run-id=run-1a2b3c4d5e6f... "What is the price of P1002?"

# 3. Override model config to demonstrate config mismatch diagnostics (reports replay config_mismatch)
DEEPSEEK_MODEL=deepseek-chat go run ./examples/demo -mode=replay -run-id=run-1a2b3c4d5e6f...
```

---

## 9. Run Query, Inspect, and Export

Set `AGENTSCOPE_MYSQL_DSN` to the recording database for commands that read MySQL. The Demo's Record mode applies the migrations, including the Run listing index.

```bash
go run ./cmd/agentscope runs --agent-type demo-agent --status succeeded --limit 20 --json
go run ./cmd/agentscope runs --agent-type demo-agent --status succeeded --limit 20 --cursor NEXT_CURSOR
go run ./cmd/agentscope inspect run RUN_ID --json
go run ./cmd/agentscope export run RUN_ID --format replay
go run ./cmd/agentscope export run RUN_ID --format diagnostic --max-text-bytes 1024
go run ./cmd/agentscope inspect snapshot testdata/snapshots/snapshot-v1.json
```

`runs` sorts by start time and ID. Use the same filters on subsequent pages. `--from` and `--to` accept RFC3339 timestamps and form an inclusive lower and exclusive upper bound. A cursor marks a position across queries. The data can change between pages.

Snapshot inspection works offline with only a file path. Inspect shows run and recording status separately, retains unfinished calls, and reports how many model calls omitted token usage. Snapshot loading and export accept files up to 16 MiB, including the JSON envelope and whitespace. Exit codes are `0` for success, `2` for invalid arguments or configuration, and `3` for file or storage failures.

Replay Snapshot files preserve business data. Keep them private and protect copies exported with `--out`. Default exports go to the Git-ignored `.agentscope/snapshots/` directory. Export uses a temporary file in the destination directory and commits it after successful encoding. The SHA-256 digest detects accidental modifications. File authenticity requires a separate trust mechanism.

Diagnostic exports and Inspect output protect recognizable credentials and truncate display text to 4096 bytes per field by default. Use `--policy PATH` for additional redaction and `--truncate-policy PATH` for additional text selection. Both accept a JSON object such as `{"rules":[{"target":"tool.output","path":"$.customer.email"}]}`. Choose policies appropriate to the business data before sharing. `replay.OpenFileSession` accepts Replay Snapshot files and checks their readiness for strict replay.

## 10. Compare Recorded Traces

```bash
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json --json
go run ./cmd/agentscope diff run baseline-run-id run candidate-run-id
go run ./cmd/agentscope diff run baseline-run-id snapshot testdata/diff/diff-candidate.json --show-unchanged
```

The synthetic files exercise repeated `lookup` calls and a candidate recording that stopped during the second call. The completed call can be compared, the pending call remains visible, and the unobserved candidate tail is reported as a recording gap. File-to-file comparison runs offline. A `run` source uses `AGENTSCOPE_MYSQL_DSN`, and the two source types can be mixed in either order.

Diff compares original Run data and Replay Snapshots. Use `inspect snapshot` to view Diagnostic Exports, whose transformed values cannot support exact comparison. The report shows field paths and safe summaries. Default text hides unchanged steps, `--show-unchanged` expands them, and JSON always includes the full comparable alignment. First Divergence identifies the earliest confirmed execution change. Subsequent Difference describes execution order. Conditions, metrics, and observation gaps are reported independently.

Diff compares two recorded histories in memory. Replay matches incoming calls against a single recording and stops on the first mismatch. Diff exits with `0` after a successful comparison, including when differences exist. Invalid arguments or configuration return `2`. File, storage, structure, or alignment limit errors return `3`.

## 11. Evaluate a Recorded Trace

```bash
go run ./cmd/agentscope eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-pass.json
go run ./cmd/agentscope eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-fail.json --json
go run ./cmd/agentscope eval run RUN_ID --rules rules.json
```

The first six rules pass offline. The seventh rule in the [second file](testdata/evaluate/eval-rules-fail.json) caps total tokens at 100. The first call reported 12 tokens, but Step 4 omitted usage. The report identifies that gap at Sequence 8 as `insufficient_evidence`. A proven violation yields `assertion_failed`. Both outcomes fail the rule. Every rule runs in declaration order.

Use original Replay Snapshots for file evaluation. Diagnostic Exports are rejected because redaction can change the evidence. The database source uses `AGENTSCOPE_MYSQL_DSN`. Neither source runs the agent. For CI, invoke the compiled binary directly to preserve exit codes. All rules passing returns `0`, a completed report with failed rules returns `1`, invalid arguments or configuration return `2`, and input, execution or output errors return `3`.

## 12. Run a Regression Suite

```bash
go build -o agentscope-cli.exe ./cmd/agentscope
./agentscope-cli.exe test --suite testdata/regression/suite.json --json
```

On Windows PowerShell, use `.\agentscope-cli.exe`. The sample passes its baseline case and fails the candidate's tool argument rule at Sequence 4, so the command exits with `1`. Copy the configuration into the same directory and keep only `complete-baseline` to verify exit code `0`. [Sample suite](testdata/regression/suite.json)

The suite has its own `schema_version: "1.0.0"`. Each case uses `rule_set` to reference a versioned Eval configuration in `rule_sets`. The required `candidate` and optional `baseline` can each be a stored Run or an original Replay Snapshot. Resolve relative snapshot paths from the suite file's directory. The CLI runs cases in declaration order and retains the candidate evaluation if a later baseline read or comparison fails. The optional Diff gives diagnostic context, and rules determine whether the candidate passes.

| Exit code | Suite result |
| --- | --- |
| `0` | All cases passed. |
| `1` | The report was written and at least one case failed its rules. |
| `2` | Invalid arguments, suite configuration, or required database configuration. |
| `3` | Read, execution, or output failure. This takes precedence over rule failures. |

### Run the Agent in Go tests

- `agentscopetest.ReplayCase` uses the current Agent, configuration, and tool definitions for strict replay. Rules use evidence from the original snapshot. Offline tests require no model credentials, MySQL, or external network.
- `agentscopetest.RecordCase` runs with injected models and tools, then returns the raw snapshot and evaluation result. The default controlled regression test uses a local TLS server and runs without MySQL or a live model.
- `TestLiveProviderRegression` skips by default. To run it, set `AGENTSCOPE_LIVE_E2E=1`, `DEEPSEEK_API_KEY`, and `DEEPSEEK_MODEL`. The test records in memory and allows at most two model calls per case. [Runnable Go example and live test command](test/integration/README.md#m24-回归测试)

```bash
go test -v -count=1 ./agentscopetest -run '^TestStrictReplay$'
go test -v -count=1 ./test/integration -run '^TestControlledProviderRegression$'
```

## License

This project is licensed under the [MIT License](LICENSE).
