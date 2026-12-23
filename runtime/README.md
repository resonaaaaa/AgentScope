# AgentScope Runtime · M4.3

Runtime 接收任务并持久化调度状态。独立 Worker 领取任务，为每个 Attempt 创建一个 SDK Run，执行本地 Agent，再向 Runtime 提交结果。任务事件通过 HTTP 分页读取，暂未开放 SSE 或投递 Outbox。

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
| GET /v1/tasks/{id}/events | 200，events 按 sequence 升序，after 为排他的上次序号，默认 0 |

- 必填 agent_type、agent_version、非 null 的 input。config 需为对象，默认 `{}`。schema_version 默认 `1`。策略默认优先级 0、最多 3 次尝试、单次超时 300 秒。可传未来的 RFC3339 时间 execution_policy.deadline_at，精度为微秒。超时、尝试次数和截止时间本期仅冻结，尚无后台执行或过期扫描。
- 创建请求上限 8 MiB，输入与配置各限 4 MiB。拒绝重复 JSON 键、未知顶层字段及客户端指定 owner_id。身份来自 Bearer 令牌。任务详情包含原始业务数据，调用端应限制展示和日志。
- Idempotency-Key 可选，最长 128 字节，按 Owner 隔离，区分大小写。未传时每次新建。有效期 24 小时，从首次创建计。默认值、对象键序和空白规范化后再比较，数组顺序和数字字面值保留。相同键不同请求返回 409，过期后可重新绑定。连接中断导致提交结果不明确时应携带原键和相同请求重试。
- 列表固定按 created_at、task_id 倒序。列表与事件的 limit 均默认 20，范围 1–100。分页只提供稳定位置，翻页期间任务可能改变状态。
- 响应头 X-Request-ID 由服务端生成。错误体示例为 `{"error":"task_not_found","request_id":"…"}`。参数错误 400、未认证 401、禁止访问 403、不存在或其他 Owner 的任务 404、状态或幂等冲突 409、内部错误 500、存储不可用 503。接口不返回数据库原因。日志记录请求编号、Owner、任务编号、路由和状态，不记录输入、配置或令牌。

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

终态提交成功返回 204。Runtime 保存操作及规范化请求的摘要。相同身份、Attempt 和令牌重放同一结果仍返回 204，不同结果返回 409。未提交过结果的旧租约不能用来写入。Worker 在网络中断或服务端错误时用同一份提交重试，最长 12 秒。

数据库时间决定租约是否有效。租期 30 秒，截止时间更早时以截止时间为准。Worker 每 10 秒发送心跳，每 2 秒对运行中的 Attempt 续租。心跳超过 45 秒未更新时，后台每 5 秒扫描并标记 offline。离线后需重新注册。心跳不延长租约，离线也不提前转移执行权。

回收器每秒扫描一次，锁定任务后复核当前 Attempt、Worker、令牌和有效期。锁冲突留到下轮。过期 Attempt 进入 lost，仍有尝试次数的任务重新排队。超过次数或截止时间的任务进入 failed，分别记录 `max_attempts_exceeded` 和 `task_deadline_exceeded`。用户取消优先，运行中的 Worker 在下一次启动或续租收到 409 后释放执行权。单次执行超时记录 attempt_timeout，允许在剩余次数内重试。失去租约后 Worker 取消 Agent 上下文，由 Runtime 回收。

## 接入自己的 Agent

参照 [命令入口](../cmd/agentscope-worker/main.go) 创建 `worker.Registry`，用类型、版本和 Schema 版本组成的 `worker.AgentKey` 注册 Factory。启动 `worker.Run` 后注册表冻结。每次执行都会调用 Factory.New 读取冻结配置，随后 Agent.Execute 接收输入和 [Execution](../worker/registry.go)。Agent 自行组织循环，用 Execution 调用模型或工具，退出前关闭流并等待并发调用结束。

对明确可重试的错误返回 `*worker.AgentError` 并设置 Retryable。Message 会出现在 Owner 的尝试历史中，只填写可公开的摘要。Cause 留在进程内。普通错误默认不重试，网络超时和 SDK 记录不可用会建议重试。Runtime 根据取消状态、截止时间和最大尝试次数作最终决定。

收到退出信号后停止领取并请求排空。关闭宽限期内允许现有任务完成，超期取消上下文并释放执行权。Agent 应响应 ctx.Done()。Worker 最多额外等待 2 秒让 Agent 返回，无法强制停止忽略取消的 Go 代码。系统提供至少一次执行，外部写操作应自行去重。

## 设计与存储

[HTTP](transport/http/) 解析身份与 DTO，[应用服务](application/) 组织事务并调用[状态机](domain/)，[端口](ports/) 隔离 [MySQL](infrastructure/mysql/) 实现。Runtime 不依赖 SDK 调用流程。领取先锁 Worker，再按优先级降序、创建时间和 ID 升序用 SKIP LOCKED 选择能力完全匹配的任务。任务、Attempt、递增令牌、租约、事件与 Outbox 同事务提交。TaskEvent 与 SDK ExecutionEvent 独立。

创建时先用 Owner 和键的复合主键占位。并发冲突走 MySQL 的无变化更新并锁定原记录，在锁内比较请求摘要及有效期。新任务、冻结定义、TaskCreated、待投递 Outbox 和幂等记录在同一事务提交。任务 ID、事件 ID 和 Outbox ID 使用 UUIDv7。普通 JSON 保存为规范化字节，以免数据库转换高精度数值。输入配置合计超过 64 KiB 后转入独立 task_payloads 表，与任务共用事务。尚未接对象存储。

取消在 Owner 条件下锁定任务，按旧状态和版本更新，受影响行数须为 1。所有事件写入者先持有任务行锁，在锁内按任务分配下一序号，再写入独立 Outbox。历史查询仅校验归属，不加载大载荷。若取消请求先提交，后到的成功或失败也按取消结算，不保存输出。

成功结果以保留数字字面量的规范化 JSON 字节写入 task_results。结果、Attempt、任务状态、租约删除、事件与 Outbox 在同一事务内提交。SDK 记录由 Worker 单独写入，Run 元数据包含 task_id、attempt_id 和 worker_id。进程崩溃后可按 attempts 返回的 run_id 查看已落库的部分事件。

[迁移](infrastructure/mysql/migrations/) 使用独立 runtime_schema_migrations 版本表。与 M3 共享迁移执行代码，保留 M3 原有表、脚本和版本记录。运行时不自动执行迁移，也不执行 down。

## 验证

```powershell
go test ./worker ./runtime/... ./cmd/agentscope-runtime ./cmd/agentscope-worker
$env:AGENTSCOPE_RUNTIME_TEST_DSN = 'user:password@tcp(127.0.0.1:3306)/runtime_test'
go test -race -count=1 -v ./worker ./runtime/...
```

使用独立测试库，测试会写入合成任务并主动断开自己的事务连接。未提供测试 DSN 时跳过真实 MySQL 用例。Linux CI 使用 MySQL 8.0 并检查 TestRuntimeMySQL、TestSchedulerMySQL、TestExecutionMySQL 和 TestWorkerProcesses 实际通过。进程测试会构建 Worker、丢弃领取和结果响应，终止一个子进程并等待真实租约过期和接管。
