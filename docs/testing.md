# AgentScope 测试策略与覆盖范围清单（Testing Strategy & Coverage Inventory）

> **文档定位**：本文档记录 AgentScope 的测试分层、已验证的覆盖范围、运行环境与门控条件、工程保证边界以及当前 CI 策略。设计草案见 [M2 设计草案](./design/M2设计草案.md)，已实现类型参考见 [core-types.md](./design/core-types.md)。

---

## M3 交付验收

在 Linux 干净检出根目录执行 `bash testdata/consumer/check.sh`，覆盖独立模块构建、依赖、vet、非缓存与竞态测试、联合工作区和 CLI 新样本。执行 `bash testdata/consumer/verify.sh` 验证仓库外四种依赖组合，先使用源码替换，再使用本地候选代理和独立模块缓存。需要预备第三方依赖或可达的 Go 代理。MySQL 测试仅在独立空库中按 CI 顺序执行，真实 DeepSeek 调用独立启用。见 [M3 验收报告](acceptance/M3验收报告.md)。

## 1. 测试层次（Test Layers）

| 层次 | 测试对象 | 主要目的 | CI 执行方式 |
| --- | --- | --- | --- |
| **OpenTelemetry** | `agentscope/observer_test.go`、`observability/otel`、`examples/otel` | 核对三模式追踪、流式收尾、并发工具来源、指标、隐私与本地 OTLP/HTTP 导出 | `unit` 验证核心观察接口，`otel` 独立运行两个新模块的 vet 和竞态测试，再验证离线示例和五模块工作区。见[接入指南](../observability/otel/README.md) |
| **Unit Tests** | `agentscope`、`internal/demoagent`、`provider/deepseek`、`recording`、`replay`、`examples/demo`、`internal/storage/mysql`（迁移校验） | 验证领域校验、Agent 循环、协议映射、录制状态机、匹配器、游标与配置解析等局部逻辑与边界条件 | **默认进入 CI**（`unit` job 执行 `go test -count=1 ./...`） |
| **Replay Tests** | `replay/`（`Session`、`Matcher`、`ReplayModel`、`ReplayToolExecutor`、`ReplayRun`、`Tripwire`） | 验证严格离线重放、请求语义匹配、历史错误恢复、首个偏离保留及真实入口阻断 | **默认进入 CI**（随 `go test -count=1 ./...` 执行，内部使用 `InMemoryRecorder` 或 `httptest.NewTLSServer`） |
| **Integration Tests** | `internal/storage/mysql`、`test/integration`（MySQL + `httptest` + `recording` + `replay`） | 验证真实 MySQL 8.0 迁移、持久化读写、跨连接池断网重放、偏离矩阵、Tripwire 绕过拦截及损坏录制拒绝 | **需设置 `AGENTSCOPE_MYSQL_TEST_DSN`**；CI 中由 `mysql-integration` job 挂载 `mysql:8.0` 服务执行 |
| **E2E Tests（Live）** | `test/integration/live_test.go`（`TestLiveDeepSeekRecordReplay`） | 验证真实 DeepSeek API 录制（含两个只读工具调用）后通过 MySQL 离线重放的完整链路 | **不默认进入 CI**；需显式设置 `AGENTSCOPE_LIVE_E2E=1`、`DEEPSEEK_API_KEY` 与 `AGENTSCOPE_MYSQL_TEST_DSN` |

---

## 2. 测试覆盖范围（Coverage Scope）

| 模块 | 已验证的行为 |
| --- | --- |
| **Core Domain (`agentscope/`)** | 消息/角色/工具调用结构、`ModelRequest`/`ModelResponse`、工具注册去重与排序副本、未知工具 `ErrToolNotFound` 与执行分发 |
| **Agent Loop (`internal/demoagent/`)** | 工具调用循环、最终回答、整体超时、Context 取消、`MaxModelCall` 上限防越界、单轮多工具拒绝、非助手角色与非法工具 JSON 异常处理 |
| **DeepSeek Provider (`provider/deepseek/`)** | 请求/响应 DTO 转换、关闭 Thinking 与非流式约束、参数未设置与显式零值区分、`8 MiB` 响应体上限、非 2xx 与 HTTP 200 `error` 解析、`APIError` 语义与 API Key 脱敏 |
| **Recording (`recording/`)** | `RunStatus` 与 `RecordingStatus` 双状态转换、调用 `Started`/`Finished` 顺序与 `CallID` 配对、fail-closed 写入失败隔离、错误分类（`RecordError`）与 `errors.Join` 保留 |
| **Replay (`replay/`)** | 快照加载与完整性校验、深拷贝隔离、游标探测/推进与耗尽检查、JSON 语义比较（`UseNumber` 精度与脱敏摘要）、`ReplayModel`/`ReplayToolExecutor`、工具乱序识别、历史调用错误（含 `Canceled`/`DeadlineExceeded`）恢复、`ReplayRun` 首错保留与结果核验 |
| **Diff (`diff/`, `cmd/agentscope/`)** | 确定性 LCS、精确 JSON 数值、消息历史增量及回退、执行与录制失败、未知尾部、指标覆盖、首个分歧、资源上限及报告凭证保护 |
| **Tripwire (`replay/tripwire.go`)** | 拦截 `deepseek.Client` HTTP 传输层（关闭而不读取 `req.Body`）、拦截 `TripwireToolExecutor`、端到端验证重放与绕过场景下真实 HTTP 与工具调用计数均为 `0` |
| **MySQL Recorder (`internal/storage/mysql/`)** | 版本化迁移（幂等与 `MigrateDown` 回滚）、独立连接池 `Snapshot` 读取、事务边界、`FinishRun` 原子最终化、网络错误重试与提交确认（`verifyEvent`）、唯一键冲突（`ErrEventConflict`/`ErrSequenceConflict`）与 `ErrUnconfirmed` |
| **Integration & Demo (`test/integration/`, `examples/demo/`)** | 真实 MySQL 跨连接池 Record → 断网 Replay（含完整失败 Run 重放与两个只读工具）、输入/配置/模型/消息/参数/工具定义/工具名/工具参数偏离与 Tripwire 绕过、未完成/损坏录制拒绝、`.env` 与环境变量优先级及脱敏配置校验 |

---

## 3. 测试环境与运行方式

### 常用命令

```bash
# 1. 根模块测试（未配置 MySQL/Live 环境变量时，对应集成测试自动跳过）
go test -count=1 ./...

# 2. 指定包单元测试
go test -count=1 ./agentscope/... ./internal/demoagent/... ./provider/... ./recording/... ./replay/...

# 3. 编译检查
go build ./...

# 4. 格式与静态检查（建议本地提交前执行）
gofmt -l .
go vet ./...
```

### 环境变量与数据库准备

| 环境变量 | 用途 | 缺失时的行为 |
| --- | --- | --- |
| `AGENTSCOPE_MYSQL_TEST_DSN` | 指向用于测试的 MySQL 8.0 数据库（如 `agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration`） | `internal/storage/mysql` 与 `test/integration` 中依赖真实数据库的测试自动 `t.Skip` |
| `AGENTSCOPE_LIVE_E2E` | 设为 `1` 时启用 `TestLiveDeepSeekRecordReplay` | 自动 `t.Skip` |
| `DEEPSEEK_API_KEY` | 真实 DeepSeek API E2E 凭证（仅 `AGENTSCOPE_LIVE_E2E=1` 时必需） | 若开启 `AGENTSCOPE_LIVE_E2E=1` 但缺失则直接失败 |
| `DEEPSEEK_MODEL` / `DEEPSEEK_BASE_URL` | 可选，分别覆盖默认模型 `deepseek-flash` 与默认端点 | 使用默认值 |

本地启动测试 MySQL 8.0 容器示例（与 CI 保持一致）：

```bash
docker run --rm -d --name agentscope-mysql-test \
  -e MYSQL_ROOT_PASSWORD=local-test-root \
  -e MYSQL_DATABASE=agentscope_integration \
  -e MYSQL_USER=agentscope_test \
  -e MYSQL_PASSWORD=local-test-password \
  -p 3306:3306 \
  mysql:8.0
```

运行真实 MySQL 集成测试：

```bash
export AGENTSCOPE_MYSQL_TEST_DSN="agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration"
go test -v -count=1 ./internal/storage/mysql
go test -v -count=1 ./test/integration -run '^TestMySQL(RecordReplay|ListRuns)$'
go test -v -count=1 ./cmd/agentscope -run '^TestMySQLCLI$'
```

M2 P1 的文件、脱敏、Trace 和离线 CLI 测试只需本地文件与内存录制。

```bash
go test -count=1 ./snapshotfile ./inspect ./replay ./cmd/agentscope
go run ./cmd/agentscope inspect snapshot testdata/snapshots/snapshot-v1.json --json
```

`TestMySQLListRuns` 检查查询索引、同时间戳翻页及微秒边界。`TestMySQLCLI` 验证列表、检查、两种导出、离线文件读取、两条数据库 Run 的 Diff 以及两种混合来源顺序。存储测试先用空库验证迁移及回滚。后两个测试只清理各自生成的 Run，可复用已迁移的专用测试库。CLI 日常查询使用 `AGENTSCOPE_MYSQL_DSN`，测试只由 `AGENTSCOPE_MYSQL_TEST_DSN` 启用。

真实 Replay Snapshot 可能包含业务敏感数据，默认目录 `.agentscope/snapshots/` 受 Git 忽略保护。用于共享或提交的测试样本应为合成数据。Diagnostic Export 保留处理路径，便于审核自定义 JSONPath 脱敏和截断结果。

M2 P2 的纯 Diff 和文件 CLI 用例可以离线运行。合成样本包含重复工具调用和录制失败，基线后续模型步骤在候选侧记为观测缺口。

```bash
go test -count=1 ./diff ./replay ./inspect ./snapshotfile ./cmd/agentscope
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json --json
go test -count=1 ./...
go vet ./...
```

---

### M2.3 确定性评估

```bash
go test -count=1 ./evaluate
go test -count=1 ./inspect ./diff ./replay ./snapshotfile
go test -count=1 ./cmd/agentscope
go test -count=1 ./...
go vet ./...
```

| 入口 | 核对内容 |
| --- | --- |
| [规则编译](../evaluate/config_test.go) | 版本、字段、重复键、空值、零上限、非法路径和正则，以及 Go 与 JSON 入口的一致性。 |
| [结果与定位](../evaluate/evaluate_test.go) | 第 9.9 节两份样本各十条判定。复用同一规则集，比较执行顺序、汇总、原始事件位置和输入副本。 |
| [Run](../evaluate/run_test.go)、[工具](../evaluate/tool_test.go)、[预算](../evaluate/budget_test.go) | 预期失败、仅录制失败、JSON Pointer 与大整数、实际 Started、同名多次违规、两种覆盖缺口、负用量和累计溢出。 |
| [离线 CLI](../cmd/agentscope/eval_test.go) | 保护凭证和业务值，拒绝诊断文件、摘要损坏和超限配置，核对文本与 JSON、退出码、stderr、短写和写入错误。 |
| [MySQL CLI](../cmd/agentscope/mysql_test.go) | 保存带 `lookup` 的 Run，导出原始快照，对两种来源执行相同规则。要求 JSON 完全一致，违规指向 Step 下标 0、Sequence 2 和 `eval-call`。 |

离线复现可运行 `go run ./cmd/agentscope eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-pass.json`。将文件换成 `evaluate/eval-rules-fail.json` 后应得到 6 条通过和 1 条证据不足。集成验收使用上文独立测试库的 `TestMySQLCLI` 命令，缺少 `AGENTSCOPE_MYSQL_TEST_DSN` 时该项跳过，需单独记录。

---

### M2.4 回归测试集与 Go Testing Helper

```bash
go test -count=1 ./regression ./agentscopetest
go test -count=1 ./cmd/agentscope ./test/integration
go test -count=1 ./replay ./recording ./inspect ./evaluate ./diff ./snapshotfile
go test -count=1 ./...
go vet ./...
```

| 用例 | 核对内容 |
| --- | --- |
| `regression` | Suite 配置、重复键和 ID、规则复用、取消、Case 顺序及报告保留。 |
| `agentscopetest` | 严格 Replay、Prompt 和工具参数偏离、额外调用、未耗尽、Tripwire、预期历史失败及录制故障。 |
| `TestSuiteCLI` 等 | 文本与 JSON、四种退出码、非法配置、诊断快照、摘要损坏、数据库不可达、凭证保护和写入错误。 |
| `TestControlledProviderRegression` | 本地 TLS 和内存 Recorder，基线与修复后的候选通过，入参变化在 Sequence 4 失败，导出后 CLI 复现相同结论。 |
| `TestMySQLCLI` | 专用测试库中的 Run 和原始快照互为基线，核对规则明细与事件定位，沿用 MySQL CI Job。 |
| `TestLiveProviderRegression` | 只有 `AGENTSCOPE_LIVE_E2E=1` 才读取真实凭证。真实模型、受控只读工具及内存录制的运行方式见[集成测试指南](../test/integration/README.md)。 |

---

### M3 SDK、Eino 与多模块验证

根目录的 `./...` 不跨越独立模块。使用仓库的 go.work 执行联合检查。单独验证时进入相应模块目录再关闭工作区。

```sh
go vet ./... ./integrations/eino/... ./examples/eino/...
go test -count=1 ./... ./integrations/eino/... ./examples/eino/...
go test -race -count=1 -timeout 240s ./... ./integrations/eino/... ./examples/eino/...
```

| 入口 | 关注点 |
|---|---|
| [SDK 生命周期](../agentscope/runtime_test.go) 与 [调用测试](../agentscope/calls_test.go) | Scope、Run、操作收尾、事件顺序、流式调用及身份匹配 |
| [Eino 共用 Graph](../integrations/eino/acceptance_test.go) | 不同 Run 重用键与工具 ID，逆序回放，检查真实调用次数 |
| [Research Agent](../examples/eino/internal/research/graph_test.go) | 三种模式、快照与遗漏消费检查 |
| [离线样本](../testdata/README.md) | 验证 v1 命令行报告、预期失败和路径解析 |
| [预研归档](../experiments/eino-spike/README.md) | 升级框架时单独复核底层行为 |

在 `integrations/eino` 和 `examples/eino` 分别执行 `GOWORK=off go test -count=1 ./...` 和 `GOWORK=off go vet ./...`。Race 需要支持竞态检测的工具链。PowerShell 在单独终端中设置 `$env:GOWORK = "off"` 后执行相同的 Go 命令，省略命令前的环境变量赋值。

## 4. 测试保证与非保证（Guarantees & Limitations）

### 已经验证的工程保证

- **游标原子保护**：Replay 阶段只要发生请求或参数不匹配，Event Cursor 不会推进，且 `ReplayRun` 会保留首个偏离错误不被后续结束校验覆盖。
- **零真实依赖调用**：在严格离线 Replay（含偏离失败与 Tripwire 绕过）测试中，真实模型 HTTP 请求次数与真实工具执行次数均为 `0`。
- **持久化事务一致性**：`FinishRun` 在单个事务中原子提交 `runs` 最终状态与 `run_finished` 事件；未完成或损坏的录制在读取和 `NewSession` 阶段均被拒绝重放。
- **异常写入与冲突可测**：MySQL 集成测试覆盖提交确认丢失（`verifyEvent` 核实）、`event_id` 幂等/内容冲突与 `sequence` 冲突。
- **凭证与载荷安全**：Matcher 诊断摘要、Tripwire 阻断及 DeepSeek 错误解析均验证不泄露 API Key、JSON 键名或原始载荷。

### 尚未验证或明确的边界限制

- **并发性能与长稳压测**：尚未验证大规模并发 Recording 下的 MySQL 行锁竞争、吞吐量及长时间运行的内存/连接池资源占用。
- **并行工具调用与流式重放**：M1 明确不支持单轮多工具并行调用及流式 Token 级重放。
- **非接入边界输入**：Agent 自行访问系统时间、随机数、本地文件或未通过 `Model`/`ToolExecutor` 边界注入的外部依赖，不在 Tripwire 拦截与 Replay 一致性保证范围内。
- **协议边界**　DeepSeek 有同步和流式适配。顺序回放的游标与 M3 SDK 的身份索引分别验证。v2 记录不能直接用作 v1 分析命令的输入。

---

## 深化重构验收

按[模块清单](architecture/README.md)逐个进入目录，以 GOWORK=off 执行 go build ./...、go vet ./...、go test -count=1 ./...，并在支持 CGO 的环境执行 go test -race -count=1 -timeout 240s ./...。根目录 ./... 不包含嵌套模块。Spike 只有测试文件，无需指定可执行文件名。独立 Demo 可指定临时目录保存构建产物。

新增用例校验[固定文件清单](../testdata/compatibility.sha256)、CLI 输出字节、保护副本、协议损坏和新旧路径混用。TestMySQLCLI 在两张表写入相同 ID，分别按 run 与 sdk-run 查询。TestMySQLPublic 覆盖自建及借用连接池、重复关闭、并发幂等和取消。仅使用独立测试库，先执行要求空库的 TestMySQLRecorder。真实模型仍需单独启用。

## 5. CI 测试策略

当前 GitHub Actions 工作流（[.github/workflows/ci.yml](../.github/workflows/ci.yml)）在 `push` 与 `pull_request` 时触发以下两个并行 Job：

1. **`unit` Job**
   - 运行环境：`ubuntu-latest`，使用 `go.mod` 指定的 Go 版本。
   - 关闭工作区分别测试根模块、Eino 集成和独立 Demo，构建集成模块并运行四个示例。编译 CLI 校验离线样本，从临时目录传入 Suite 绝对路径，检查两条 Case 的状态与退出码。
   - 在仓库外临时模块使用本地 replace 编译消费用例，验证 SDK、存储、Trace、分析和 Eino。此项不能证明发布版本可下载。
   - 根模块、Eino 集成和独立 Demo 分别执行 Vet，再在临时工作区联合执行 Vet、普通测试和 Race 检测。预研模块 `experiments/eino-spike` 在工作区外单独执行 Vet 和 Race 检测。
2. **`mysql-integration` Job**
   - 服务容器：`mysql:8.0`（端口 `3306`，库 `agentscope_integration`，配健康检查）。
   - 环境变量：`AGENTSCOPE_MYSQL_TEST_DSN=agentscope_test:local-test-password@tcp(127.0.0.1:3306)/agentscope_integration`。
   - 依次执行 MySQL 存储、录制重放与 Run 列表、CLI 集成、公共存储 TestMySQLPublic 及独立 Demo 的 TestMySQLDemo。每组都检查目标测试的 PASS 行，防止跳过测试或未匹配到测试时误报成功。

> [!NOTE]
> 真实模型测试单独门控。常规 CI 的示例使用本地模型。
