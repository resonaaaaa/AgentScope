# AgentScope Runtime · M4.1

这个服务接收、查询和取消任务。创建成功的任务停在 `pending`，等待后续 Scheduler 领取。服务不会执行 Agent、创建 SDK Run 或投递 Outbox。任务事件通过 HTTP 分页读取，暂未开放 SSE。

## 启动服务

准备 Go 1.27 和一个已创建的 MySQL 8.0 数据库。在仓库根目录执行以下 PowerShell 命令。把用户名、密码和库名换成本地配置。示例令牌仅用于本机试验。

```powershell
$env:AGENTSCOPE_RUNTIME_DSN = 'user:password@tcp(127.0.0.1:3306)/agentscope_runtime'
$env:AGENTSCOPE_RUNTIME_TOKENS = '{"demo-token":"team-a"}'
go run ./cmd/agentscope-runtime -migrate
go run ./cmd/agentscope-runtime -listen 127.0.0.1:8080
```

迁移与启动分开。迁移需要建表权限，运行进程只需读写 Runtime 表。默认监听本机 8080。令牌到 Owner 的映射在启动时加载，变更后需重启。对外提供服务时应由可信入口终止 TLS，使用独立生成的高强度令牌和受限数据库账号，避免提交凭据。Ctrl+C 或 SIGTERM 触发最多 15 秒的优雅停机，随后关闭连接池。

## 提交和查询

另开 PowerShell 窗口。再次执行相同的 POST 可验证幂等重放。

```powershell
$url = 'http://127.0.0.1:8080/v1/tasks'
$headers = @{ Authorization = 'Bearer demo-token'; 'Idempotency-Key' = 'demo-1' }
$body = '{"agent_type":"research-agent","agent_version":"v1.2.0","schema_version":"1","input":{"topic":"AgentScope"},"config":{"max_steps":20},"execution_policy":{"priority":5,"max_attempts":3,"timeout_seconds":300}}'
$task = Invoke-RestMethod -Uri $url -Method Post -Headers $headers -ContentType application/json -Body $body
$id = $task.task_id
Invoke-RestMethod -Uri "${url}?status=pending&limit=20" -Headers $headers
Invoke-RestMethod -Uri "$url/$id" -Headers $headers
Invoke-RestMethod -Uri "$url/$id/attempts" -Headers $headers
Invoke-RestMethod -Uri "$url/$id/cancel" -Headers $headers -Method Post
Invoke-RestMethod -Uri "$url/$id/events?after=0&limit=20" -Headers $headers
```

| 接口 | 成功响应 |
| --- | --- |
| POST /v1/tasks | 首次 201，幂等命中 200。返回该任务当前详情 |
| GET /v1/tasks | 200，tasks 摘要数组和可选 next_cursor。可按 status 过滤，下一页传 cursor，保持原过滤条件 |
| GET /v1/tasks/{id} | 200，包含 task_id、版本、状态、时间、完整输入配置和策略。Owner 仅在服务端使用 |
| POST /v1/tasks/{id}/cancel | 200，返回当前详情。待执行时直接 cancelled，执行中进入 cancel_requested，重复取消和终态保持不变 |
| GET /v1/tasks/{id}/attempts | 200，attempts 按尝试编号升序。本阶段新任务返回空数组 |
| GET /v1/tasks/{id}/events | 200，events 按 sequence 升序，after 为排他的上次序号，默认 0 |

- 必填 agent_type、agent_version、非 null 的 input。config 需为对象，默认 `{}`。schema_version 默认 `1`。策略默认优先级 0、最多 3 次尝试、单次超时 300 秒。可传未来的 RFC3339 时间 execution_policy.deadline_at，精度为微秒。超时、尝试次数和截止时间本期仅冻结，尚无后台执行或过期扫描。
- 创建请求上限 8 MiB，输入与配置各限 4 MiB。拒绝重复 JSON 键、未知顶层字段及客户端指定 owner_id。身份来自 Bearer 令牌。任务详情包含原始业务数据，调用端应限制展示和日志。
- Idempotency-Key 可选，最长 128 字节，按 Owner 隔离，区分大小写。未传时每次新建。有效期 24 小时，从首次创建计。默认值、对象键序和空白规范化后再比较，数组顺序和数字字面值保留。相同键不同请求返回 409，过期后可重新绑定。连接中断导致提交结果不明确时应携带原键和相同请求重试。
- 列表固定按 created_at、task_id 倒序。列表与事件的 limit 均默认 20，范围 1–100。分页只提供稳定位置，翻页期间任务可能改变状态。
- 响应头 X-Request-ID 由服务端生成。错误体示例为 `{"error":"task_not_found","request_id":"…"}`。参数错误 400、未认证 401、禁止访问 403、不存在或其他 Owner 的任务 404、状态或幂等冲突 409、内部错误 500、存储不可用 503。接口不返回数据库原因。日志记录请求编号、Owner、任务编号、路由和状态，不记录输入、配置或令牌。

## 设计与存储

[HTTP](transport/http/) 解析身份与 DTO，[应用服务](application/) 组织事务并调用[状态机](domain/)，[端口](ports/) 隔离 [MySQL](infrastructure/mysql/) 实现。Runtime 不依赖 SDK 调用流程。Attempt 仅保留 WorkerID、RunID 和 fencing token 等关联字段，TaskEvent 与 SDK ExecutionEvent 独立。

创建时先用 Owner 和键的复合主键占位。并发冲突走 MySQL 的无变化更新并锁定原记录，在锁内比较请求摘要及有效期。新任务、冻结定义、TaskCreated、待投递 Outbox 和幂等记录在同一事务提交。任务 ID、事件 ID 和 Outbox ID 使用 UUIDv7。普通 JSON 保存为规范化字节，以免数据库转换高精度数值。输入配置合计超过 64 KiB 后转入独立 task_payloads 表，与任务共用事务。尚未接对象存储。

取消在 Owner 条件下锁定任务，按旧状态和版本更新，受影响行数须为 1。所有事件写入者先持有任务行锁，在锁内按任务分配下一序号，再写入独立 Outbox。历史查询仅校验归属，不加载大载荷。未来的执行方可从 cancel_requested 确认取消，也可提交已实际完成的成功或失败。

[迁移](infrastructure/mysql/migrations/) 使用独立 runtime_schema_migrations 版本表。与 M3 共享迁移执行代码，保留 M3 原有表、脚本和版本记录。运行时不自动执行迁移，也不执行 down。

## 验证

```powershell
go test ./runtime/... ./cmd/agentscope-runtime
$env:AGENTSCOPE_RUNTIME_TEST_DSN = 'user:password@tcp(127.0.0.1:3306)/runtime_test'
go test -race -count=1 -v ./runtime/...
```

使用独立测试库，测试会写入合成任务并主动断开自己的事务连接。未提供测试 DSN 时跳过真实 MySQL 用例。Linux CI 使用 MySQL 8.0 并检查 TestRuntimeMySQL 实际通过。
