# AgentScope Runtime · M4.5

Runtime 接收任务并持久化调度状态。独立 Worker 领取任务，为每个 Attempt 创建一个 SDK Run，执行本地 Agent，再向 Runtime 提交结果。任务事件可分页查询，也可通过 SSE 订阅。Runtime 自带 Outbox 投递服务。

从 M4.4 升级时，先执行 Runtime 迁移 `005_delivery`，再升级服务和 Worker。M3 记录库无需新增表。已有 Agent 可以继续从头执行。

## 启动服务

准备 Go 1.27 和一个已创建的 MySQL 8.0 数据库。在仓库根目录执行以下 PowerShell 命令。把用户名、密码和库名换成本地配置。示例令牌仅用于本机试验。

```powershell
$env:AGENTSCOPE_RUNTIME_DSN = 'user:password@tcp(127.0.0.1:3306)/agentscope_runtime'
$env:AGENTSCOPE_RUNTIME_TOKENS = '{"demo-token":"team-a"}'
$env:AGENTSCOPE_WORKER_TOKENS = '{"worker-token-a":"worker-a","worker-token-b":"worker-b"}'
go run ./cmd/agentscope-runtime -migrate
go run ./cmd/agentscope-runtime -listen 127.0.0.1:8080
```

迁移与启动分开。迁移需要建表权限，运行进程只需读写 Runtime 表。默认监听本机 8080。令牌到 Owner 的映射在启动时加载，变更后需重启。对外提供服务时应由可信入口终止 TLS，使用独立生成的高强度令牌和受限数据库账号，避免提交凭据。Ctrl+C 或 SIGTERM 触发最多 15 秒的优雅停机，随后关闭连接池。

## 启动 Worker

启动 Runtime 前配置 `AGENTSCOPE_WORKER_TOKENS`，它将独立的 Bearer Token 映射到 Worker ID。与 Owner 共用令牌会导致启动失败。省略此配置时只开放 Owner 访问，后台扫描仍会运行。Worker 可领取所有 Owner 的匹配任务并读取输入和配置，只向受信任的进程发放凭据。

在另一个 PowerShell 窗口中运行以下命令。要观察接管，再启动一个使用 `worker-token-b` 的进程。两个进程应使用不同身份。

```powershell
$env:AGENTSCOPE_WORKER_TOKEN = 'worker-token-a'
$env:AGENTSCOPE_RECORDING_DSN = 'user:password@tcp(127.0.0.1:3306)/agentscope_runtime'
go run ./cmd/agentscope-worker -migrate
go run ./cmd/agentscope-worker -runtime http://127.0.0.1:8080 -concurrency 2 -shutdown-grace 30s
```

Worker 的 `-migrate` 为 M3 SDK 创建记录表，Runtime 的 `-migrate` 管理任务表。两个 DSN 可以指向同一个数据库。部署时应限制 Worker 账号只访问 SDK 表，任务状态统一通过 HTTP 更新。

M4.3 用本地注册表生成能力清单，移除了 M4.2 的 `-agent-type`、`-agent-version`、`-schema-version` 参数。内置 [echo](../cmd/agentscope-worker/main.go) 使用本地模型声明一次工具调用，工具按原值返回输入，无需外部模型密钥。配置 `delay_ms` 允许 0 到 300000 毫秒，可用于观察超时、取消和接管。

## 提交和查询

另开 PowerShell 窗口。再次执行相同的 POST 可验证幂等重放。

```powershell
$url = 'http://127.0.0.1:8080/v1/tasks'
$headers = @{ Authorization = 'Bearer demo-token'; 'Idempotency-Key' = 'echo-1' }
$body = '{"agent_type":"echo","agent_version":"1","schema_version":"1","input":{"topic":"AgentScope"},"config":{"delay_ms":200},"execution_policy":{"priority":5,"max_attempts":3,"timeout_seconds":300}}'
$task = Invoke-RestMethod -Uri $url -Method Post -Headers $headers -ContentType application/json -Body $body
$id = $task.task_id
Invoke-RestMethod -Uri "${url}?status=pending&limit=20" -Headers $headers
Invoke-RestMethod -Uri "$url/$id" -Headers $headers
Invoke-RestMethod -Uri "$url/$id/attempts" -Headers $headers
for ($i = 0; $i -lt 20; $i++) {
    $state = Invoke-RestMethod -Uri "$url/$id" -Headers $headers
    if ($state.status -in 'succeeded','failed','cancelled') { break }
    Start-Sleep -Seconds 1
}
if ($state.status -eq 'succeeded') {
    Invoke-RestMethod -Uri "$url/$id/result" -Headers $headers
}
Invoke-RestMethod -Uri "$url/$id/events?after=0&limit=20" -Headers $headers
```

| 接口 | 成功响应 |
| --- | --- |
| POST /v1/tasks | 首次 201，幂等命中 200。返回该任务当前详情 |
| GET /v1/tasks | 200，tasks 摘要数组和可选 next_cursor。可按 status 过滤，下一页传 cursor，保持原过滤条件 |
| GET /v1/tasks/{id} | 200，包含 task_id、版本、状态、时间、完整输入配置和策略。Owner 仅在服务端使用 |
| POST /v1/tasks/{id}/cancel | 200，返回当前详情。待执行时直接 cancelled，执行中进入 cancel_requested，重复取消和终态保持不变 |
| GET /v1/tasks/{id}/result | 成功后返回 task_id、attempt_id、result 和 created_at。尚无结果或无权限时返回 404 |
| GET /v1/tasks/{id}/attempts | 200，attempts 按尝试编号升序。尚未领取时返回空数组 |
| GET /v1/tasks/{id}/checkpoints | 返回快照元数据，按 sequence 升序，支持 after 和 limit，不返回业务状态 |
| POST /v1/tasks/{id}/checkpoints/{checkpoint}/select | 在 pending 期间选择本任务的历史恢复点，成功返回 204 |
| DELETE /v1/tasks/{id}/checkpoints | 只允许清理已成功、失败或取消任务的全部快照及其载荷，成功返回 204 |
| GET /v1/tasks/{id}/events | 200，events 按 sequence 升序，after 为排他的上次序号，默认 0 |

- 必填 agent_type、agent_version、非 null 的 input。config 需为对象，默认 `{}`。schema_version 默认 `1`。策略默认优先级 0、最多 3 次尝试、单次超时 300 秒。可传未来的 RFC3339 时间 execution_policy.deadline_at，精度为微秒。超时、尝试次数和截止时间本期仅冻结，尚无后台执行或过期扫描。
- 创建请求上限 8 MiB，输入与配置各限 4 MiB。拒绝重复 JSON 键、未知顶层字段及客户端指定 owner_id。身份来自 Bearer 令牌。任务详情包含原始业务数据，调用端应限制展示和日志。
- Idempotency-Key 可选，最长 128 字节，按 Owner 隔离，区分大小写。未传时每次新建。有效期 24 小时，从首次创建计。默认值、对象键序和空白规范化后再比较，数组顺序和数字字面值保留。相同键不同请求返回 409，过期后可重新绑定。连接中断导致提交结果不明确时应携带原键和相同请求重试。
- 列表固定按 created_at、task_id 倒序。列表与事件的 limit 均默认 20，范围 1–100。分页只提供稳定位置，翻页期间任务可能改变状态。
- 响应头 X-Request-ID 由服务端生成。错误体示例为 `{"error":"task_not_found","request_id":"…"}`。参数错误 400、未认证 401、禁止访问 403、不存在或其他 Owner 的任务 404、状态或幂等冲突 409、内部错误 500、存储不可用 503。接口不返回数据库原因。日志记录请求编号、Owner、任务编号、路由和状态，不记录输入、配置或令牌。

## 订阅任务事件

使用创建任务的 Owner 凭据连接 SSE。首次连接可传 `after`，重连时 `Last-Event-ID` 优先。两个游标都表示已经处理完的任务内序号，不包含该事件。

```powershell
curl.exe -N -H "Authorization: Bearer demo-token" -H "Accept: text/event-stream" "$url/$id/events/stream?after=0"
curl.exe -N -H "Authorization: Bearer demo-token" -H "Last-Event-ID: 2" "$url/$id/events/stream"
```

SSE 的 `id` 是 Sequence，`event` 是事件类型，`data` 与历史接口的单条 TaskEvent 一致。客户端应在完成业务处理后保存序号，使用全局唯一的 event_id 去重。终态任务补齐历史后主动断开。未经认证返回 401，其他 Owner 的任务返回 404。该接口只提供任务级事件，详细模型和工具调用仍通过 SDK Recording 查询。

Runtime 按每批 64 条从 MySQL 读取。本机 Hub 每个连接只保留一个唤醒信号，每秒从数据库补读一次，跨实例或通知丢失时仍可追上进度。连接每 15 秒发送注释心跳，每次写入和刷新最多等待 5 秒。反向代理需允许长连接并关闭响应缓冲。

### Outbox 的交付边界

Runtime 默认向本机 Hub 发布。可通过 [EventPublisher](ports/outbox.go) 接入其他消费者。Delivered 表示 Publisher 已确认，客户端的处理位置仍由客户端维护。

每批最多领取 16 条，领取权有效期 30 秒，单次发布的上下文超时为 10 秒。不同任务可并行，同一任务只投递最早未确认的事件。发布成功后进程崩溃可能触发重复发布，接入方需按 event_id 幂等处理。失败从 1 秒开始指数退避，最多 300 秒。连续失败达到 5 次后状态为 failed，仍会重试。排障时关注 outbox_events 的 attempts、available_at 和 last_error。消息正文和原始发布异常不会写进 last_error。

## 健康检查和 OpenTelemetry

- `GET /health/live` 返回 200 表示进程可响应。
- `GET /health/ready` 检查运行上下文、数据库连通性和迁移字段。不可用时返回 503。Worker 离线不会使 Runtime 失去就绪状态。

两个探针均无需令牌，只返回状态码。设置以下环境变量后分别启动 Runtime 和 Worker。指向支持 OTLP/HTTP 的 Collector 基地址，进程会追加 /v1/traces 和 /v1/metrics。

```powershell
$env:OTEL_EXPORTER_OTLP_ENDPOINT = 'http://127.0.0.1:4318'
```

未配置端点或设置 `OTEL_SDK_DISABLED=true` 时命令不启用导出。服务名为 agentscope-runtime 和 agentscope-worker。Trace 使用 W3C traceparent 和 tracestate，不保存 Baggage。每次 Attempt 开启独立 Trace，链接提交 Span 与可用的上一次 Attempt Span。SDK Run、模型、工具和快照操作在 Attempt 下追踪。HTTP 日志用 trace_id 和 span_id 关联请求。导出异步执行，不参与业务提交。

指标前缀为 `agentscope.`。利用 tasks.pending、outbox.pending 和 outbox.oldest_pending_age 判断积压。多个 Runtime 共享数据库时按实例取最大值，避免对同一积压重复求和。worker.executing、attempt.duration、scheduler.lease_lost、sse.active、sse.backfilled 和 sse.slow_consumers 分别帮助定位执行、租约和连接问题。指标不使用业务 ID 作为标签。需要 Prometheus 时，可由 Collector 将 OTLP 指标转换为抓取端点。

## Worker HTTP 协议

以下路径均以 `/v1/worker` 为前缀，身份只取自认证信息。除查询自身使用 GET 外，其余均使用 POST。

| 路径 | 请求和结果 |
|---|---|
| GET /v1/worker | 查询自身状态和能力，不更新心跳 |
| /register | 提交 `{"max_concurrency":2,"capabilities":[{"agent_type":"echo","agent_version":"1","schema_version":"1"}]}`。重新注册覆盖能力并恢复 active |
| /heartbeat、/drain | 返回当前 Worker。排空后拒绝新分配，允许已有任务续租 |
| /claims | 每次新领取使用新的 UUIDv7 作为 Idempotency-Key。200 返回 task、attempt 和 lease，无匹配或已满返回 204。响应丢失时用原键重试，原租约失效后返回 409 |
| /attempts/{id}/start、/renew | 提交 `{"fencing_token":1}`，令牌以领取结果为准。首次启动将 leased 改为 running。续租仅对运行中的有效 Attempt 开放 |
| /attempts/{id}/release | 同样提交令牌。成功返回 204。用户取消时任务进入 cancelled，否则本次尝试计为失败并按剩余次数重排 |
| /attempts/{id}/run | 提交 fencing_token 和 run_id，执行前绑定独立的 Run。以下终态提交沿用这两个字段 |
| /attempts/{id}/complete | 额外提交 result，必须是有效 JSON，原始和规范化大小均不得超过 1 MiB |
| /attempts/{id}/fail | 额外提交 `"error":{"code":"rate_limited","message":"retry later","retryable":true}`。SDK 启动失败时可省略尚未绑定的 run_id |
| /attempts/{id}/cancel | 确认用户已经请求的取消，不能用于主动放弃任务 |
| /attempts/{id}/checkpoints/save | 提交 fencing_token、request_id 和 state，返回 checkpoint 元数据 |
| /attempts/{id}/checkpoints/load | 提交 fencing_token，默认返回最新快照，可用 checkpoint_id 指定本任务的历史记录 |
| /attempts/{id}/effects/record | 提交 fencing_token、effect_key 和 output，记录已完成操作 |
| /attempts/{id}/effects/lookup | 提交 fencing_token 和 effect_key，查找已记录的 output |

终态提交成功返回 204。Runtime 保存操作及规范化请求的摘要。相同身份、Attempt 和令牌重放同一结果仍返回 204，不同结果返回 409。未提交过结果的旧租约不能用来写入。Worker 在网络中断或服务端错误时用同一份提交重试，最长 12 秒。

数据库时间决定租约是否有效。租期 30 秒，截止时间更早时以截止时间为准。Worker 每 10 秒发送心跳，每 2 秒对运行中的 Attempt 续租。心跳超过 45 秒未更新时，后台每 5 秒扫描并标记 offline。离线后需重新注册。心跳不延长租约，离线也不提前转移执行权。

回收器每秒扫描一次，锁定任务后复核当前 Attempt、Worker、令牌和有效期。锁冲突留到下轮。过期 Attempt 进入 lost，仍有尝试次数的任务重新排队。超过次数或截止时间的任务进入 failed，分别记录 `max_attempts_exceeded` 和 `task_deadline_exceeded`。用户取消优先，运行中的 Worker 在下一次启动或续租收到 409 后释放执行权。单次执行超时记录 attempt_timeout，允许在剩余次数内重试。失去租约后 Worker 取消 Agent 上下文，由 Runtime 回收。

## 接入自己的 Agent

参照 [命令入口](../cmd/agentscope-worker/main.go) 创建 `worker.Registry`，用类型、版本和 Schema 版本组成的 `worker.AgentKey` 注册 Factory。启动 `worker.Run` 后注册表冻结。每次执行都会调用 Factory.New 读取冻结配置，随后 Agent.Execute 接收输入和 [Execution](../worker/registry.go)。Agent 自行组织循环，用 Execution 调用模型或工具，退出前关闭流并等待并发调用结束。

对明确可重试的错误返回 `*worker.AgentError` 并设置 Retryable。Message 会出现在 Owner 的尝试历史中，只填写可公开的摘要。Cause 留在进程内。普通错误默认不重试，网络超时和 SDK 记录不可用会建议重试。Runtime 根据取消状态、截止时间和最大尝试次数作最终决定。

收到退出信号后停止领取并请求排空。关闭宽限期内允许现有任务完成，超期取消上下文并释放执行权。Agent 应响应 ctx.Done()。Worker 最多额外等待 2 秒让 Agent 返回，无法强制停止忽略取消的 Go 代码。系统提供至少一次执行，外部写操作应自行去重。

## 保存与恢复业务状态

Agent 在明确的业务边界保存完整状态。下面的代码放在 Execute 内，`e` 是 Worker 注入的 `*worker.Execution`。首次执行时 Resume 返回 nil。恢复时返回本次 Attempt 启动时选定的独立副本。Latest 会查询数据库当前最新的快照，可能与显式选择的历史恢复点不同。

```go
var state struct {
    Next int `json:"next"`
}
if cp := e.Checkpoint().Resume(); cp != nil {
    if err := json.Unmarshal(cp.State, &state); err != nil {
        return nil, err
    }
}
// 完成一个业务步骤后，保存下一步的位置及继续执行所需的数据。
state.Next++
raw, err := json.Marshal(state)
if err != nil {
    return nil, err
}
if _, err := e.Checkpoint().Save(ctx, raw); err != nil {
    return nil, err
}
```

Save 为一次逻辑保存生成请求 ID，传输失败时复用。Agent 需要跨多次方法调用重试时使用 SaveWithID，相同 Attempt 内的同一 ID 只能对应同一份状态。状态必须是非 null JSON，规范化前后都不超过 1 MiB。Runtime 在任务行锁内分配独立序号，校验 Worker、当前 Attempt、令牌和租期。同一任务的序号跨 Attempt 递增。最新载荷缺失或摘要不符会报告 checkpoint_corrupt，不会回退到旧状态。

恢复默认选择最新快照。要从历史位置开始，可在任务重新排队且尚未领取时调用 select。选择持续到成功保存新快照。每次 Start 固定来源，重复 Start 不会改变它。Attempt 和新 Run 的元数据记录 resume_checkpoint_id，新的 SDK 事件序号从 1 开始。清理快照不删除 Run、Attempt、任务结果或副作用日志。当前只支持显式清理。

Agent 类型、版本或 Schema 不匹配时拒绝恢复。需要转换同类型的旧状态时，先注册目标 Factory，再调用 [Registry.RegisterMigration](../worker/checkpoint.go) 指定来源、目标与直接转换函数。转换只影响当前读取的状态，元数据保留原生产者版本。任务定义仍然冻结，注册迁移不会改变调度目标。

对会产生外部副作用的步骤，先用 `e.Effects().Lookup(ctx, key)` 检查此前已确认的结果，外部操作成功后用 `e.Effects().Record(ctx, key, output)` 记录。键在同一任务的所有 Attempt 间共享，应唯一标识业务操作及参数。相同键写入不同结果会冲突。日志与快照独立，回到历史位置不会撤销外部操作。对并发调用或外部成功后、日志提交前的崩溃，仍需外部系统支持幂等。

### 复现跨进程恢复

按上文启动两个不同身份的 Worker。创建 echo 任务时更换 Idempotency-Key，将 config 改为 `{"checkpoint":true,"delay_ms":90000}`。示例在工具完成后保存输出，随后等待 90 秒。查询 checkpoints 确认提交，再强制终止持有租约的进程。租约到期后，另一个进程读取已保存输出并完成任务。对照 attempts 中的两个 run_id，可看到第二次执行跳过了模型和工具调用。只在测试环境中进行此实验。

## 设计与存储

[HTTP](transport/http/) 解析身份与 DTO，[应用服务](application/) 组织事务并调用[状态机](domain/)，[端口](ports/) 隔离 [MySQL](infrastructure/mysql/) 实现。Runtime 不依赖 SDK 调用流程。领取先锁 Worker，再按优先级降序、创建时间和 ID 升序用 SKIP LOCKED 选择能力完全匹配的任务。任务、Attempt、递增令牌、租约、事件与 Outbox 同事务提交。TaskEvent 与 SDK ExecutionEvent 独立。

创建时先用 Owner 和键的复合主键占位。并发冲突走 MySQL 的无变化更新并锁定原记录，在锁内比较请求摘要及有效期。新任务、冻结定义、TaskCreated、待投递 Outbox 和幂等记录在同一事务提交。任务 ID、事件 ID 和 Outbox ID 使用 UUIDv7。普通 JSON 保存为规范化字节，以免数据库转换高精度数值。输入配置合计超过 64 KiB 后转入独立 task_payloads 表，与任务共用事务。尚未接对象存储。

取消在 Owner 条件下锁定任务，按旧状态和版本更新，受影响行数须为 1。所有事件写入者先持有任务行锁，在锁内按任务分配下一序号，再写入独立 Outbox。历史查询仅校验归属，不加载大载荷。若取消请求先提交，后到的成功或失败也按取消结算，不保存输出。

成功结果以保留数字字面量的规范化 JSON 字节写入 task_results。结果、Attempt、任务状态、租约删除、事件与 Outbox 在同一事务内提交。SDK 记录由 Worker 单独写入，Run 元数据包含 task_id、attempt_id 和 worker_id。进程崩溃后可按 attempts 返回的 run_id 查看已落库的部分事件。

[迁移](infrastructure/mysql/migrations/) 使用独立 runtime_schema_migrations 版本表。与 Recording 共用迁移执行代码。Recording 使用独立的 recording_schema_migrations 和 001_sdk 空库基线，切换时应一起更新配套实验库。运行时不自动执行迁移，也不执行 down。

## 验证

```powershell
go test ./worker ./runtime/... ./cmd/agentscope-runtime ./cmd/agentscope-worker
$env:AGENTSCOPE_RUNTIME_TEST_DSN = 'user:password@tcp(127.0.0.1:3306)/runtime_test'
go test -race -count=1 -v ./worker ./runtime/...
```

使用独立测试库，测试会写入合成任务并主动断开自己的事务连接。未提供测试 DSN 时跳过真实 MySQL 用例。Linux CI 使用 MySQL 8.0 并检查 TestRuntimeMySQL、TestSchedulerMySQL、TestExecutionMySQL、TestCheckpointMySQL、TestOutboxMySQL、TestStreamMySQL 和 TestWorkerProcesses 实际通过。进程测试会构建 Worker、丢弃领取和结果响应，终止一个子进程并等待真实租约过期和接管。测试内的 OTLP/HTTP 接收端解码实际导出数据，并模拟拒收。无需外部 Collector。
