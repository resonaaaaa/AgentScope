# Console 使用的 Runtime 契约

## M5.5 Observability（系统健康、快照与指标趋势）

依据 [观测领域模型](../runtime/domain/observability.go)、[观测服务](../runtime/application/observability.go)、[Prometheus 适配器](../runtime/infrastructure/prometheus/client.go) 与 [管理路由](../runtime/transport/http/admin.go)。前端使用通用 Operator 探测（先查 `GET /v1/admin/session`，仅当返回 `404 not_found` 时回退 `/v1/admin/worker-summary`，401/403 不回退）。

| 端点 | 所需权限 | 调用约定 |
|---|---|---|
| `GET /v1/admin/session` | 任意已认证 Operator | 返回 `operator_id` 与 `permissions`，作为通用管理会话探测入口。 |
| `GET /v1/admin/observability/health` | `observability:read` | 返回 `observed_at`、`instance_id`、`deployment_env`、分项组件健康（`runtime_live`/`runtime_ready`/`mysql`/`dispatcher`/`worker_pool`/`metrics`）与本实例 `dispatcher` 进度。 |
| `GET /v1/admin/observability/snapshot` | `observability:read` | 短只读快照返回同一数据库时间下的 `worker_pool` 槽位利用率与 `outbox` 分组积压（`pending`/`claimed`/`failed`/`undelivered_total`/`oldest_pending_age_seconds`）。 |
| `GET /v1/admin/observability/metrics` | `observability:read` | 仅接受固定枚举 `group`（`tasks`/`attempts`/`workers`/`outbox`/`sse`）与 `window`（`15m`/`1h`/`6h`/`24h`），禁止任意 PromQL。缺失采样点以 `null` 表示；上游未配置或不可达返回 `503 metrics_not_configured` / `metrics_unavailable`。 |

## M5.4 Execution Explorer（只读执行探索器）

依据 [执行领域模型](../runtime/domain/execution.go)、[执行用例](../runtime/application/execution.go)、[录制读取器](../runtime/infrastructure/recording/reader.go) 与 [执行路由](../runtime/transport/http/execution.go)。所有接口均走 Owner Bearer 鉴权，复用 [OwnerAPI](src/api/tasks.ts) 扩展（见 [executions.ts](src/api/executions.ts)）。纯 Operator 凭证不能访问录制与执行探索器接口。

| 端点（相对于 `/v1/tasks/{id}`） | 调用约定 |
|---|---|
| `GET /execution` | 短只读快照取得任务摘要、Attempt 列表、有效 `current_lease`、`resume_checkpoint_id`、`resumed_at` 与各自校验后的 W3C `trace_id`。 |
| `GET /attempts/{attemptID}/run` | 返回 `recording_state`（`unbound`/`disabled`/`not_found`/`unavailable`/`corrupt`/`budget_exceeded`/`in_progress`/`incomplete`/`complete`）、`through_sequence`、`run`、`inspect` 与 `usage`（Confirmed 与 Observed 分开展示）。支持 `?head_only=true` 用于前台 5 秒轻量末序号探测。 |
| `GET /attempts/{attemptID}/run/events` | 固定 `through_sequence` 窗口按 Recording 序号翻页（`after`、`limit` 1–100），序号以十进制字符串传输。 |
| `GET /attempts/{attemptID}/run/calls` | 固定 `through_sequence` 窗口按调用起始序号翻页，支持 `start_sequence` 精确定位。 |
| `GET /checkpoints`、`GET /checkpoints/{checkpointID}` | 列表复用现有接口并新增可选 `state_bytes`；单条查询用于跨页定位恢复来源，不返回 `state`。 |
| `GET /effects`、`GET /effects/accesses`、`GET /effects/{effectID}/accesses` | 返回受保护的 `business_key_preview`、首写 Attempt 与已提交访问记录（`miss`/`created`/`reused`/`hit`）及 `access_history_started_at`。 |
| `POST /execution/preview` | 受控按需纯文本预览（默认关闭返回 `403 preview_disabled`），仅存前端组件临时状态，切尝试/关闭/断会话清空。 |

错误码补充：`403 preview_disabled`、`409 recording_corrupt` / `recording_budget_exceeded` / `window_invalid`、`422 preview_rejected`、`503 recording_disabled` / `recording_unavailable`。

## M5.3 Worker 管理

依据 [管理路由](../runtime/transport/http/admin.go)、[管理领域模型](../runtime/domain/admin.go)、[管理用例](../runtime/application/admin.go) 与 [Runtime 说明](../runtime/README.md)。管理接口使用独立的 Operator Bearer 凭证（`AGENTSCOPE_OPERATOR_TOKENS`），禁止回退使用 Owner Token，也不调用 `/v1/worker*` 节点私有路由。

| 端点 | 所需权限 | 调用约定 |
|---|---|---|
| `GET /v1/admin/worker-summary` | `workers:read` | 全局统计与管理会话探测入口。返回 `observed_at`、`total`、`active`、`idle`、`busy`、`draining`、`unavailable`、`permissions`。 |
| `GET /v1/admin/workers` | `workers:read` | 可选 `status`（`active`/`draining`/`offline`）、`agent_type`、`limit`（1–100，默认 20）、`cursor`。按 `worker_id` 升序返回 `observed_at`、`workers`、`next_cursor?`。 |
| `GET /v1/admin/workers/{workerID}` | `workers:read` | 返回 `observed_at`、`worker`、`leases`（有效租约列表，仅含 `task_id`、`attempt_id`、`expires_at`）。同时承担 Drain 状态查询。 |
| `GET /v1/admin/workers/{workerID}/attempts` | `workers:read` | 可选 `limit`、`cursor`。按 `created_at DESC, attempt_id DESC` 返回 `attempts`、`next_cursor?`。不含 `error_message`、`fencing_token`、`owner_id`。 |
| `GET /v1/admin/workers/{workerID}/heartbeats` | `workers:read` | 可选 `limit`、`cursor`。按 `received_at DESC, seq DESC` 返回 `heartbeats`、`next_cursor?`、`retention_seconds`、`collection_started_at`。 |
| `POST /v1/admin/workers/{workerID}/drain` | `workers:drain` | 正文仅含 `{"expected_registration_id":"..."}`，关闭自动重试。成功返回 `200`、`observed_at`、`worker`、`changed`。 |

错误码映射：
- `400 invalid_request`：非法参数、非法或筛选不匹配的游标、非法 Drain 请求体。
- `401 unauthorized`：缺失、无效或非 Operator 凭证，前端终止管理会话并清理管理缓存（保留有效 Owner 会话）。
- `403 forbidden`：缺少对应权限，局部提示，不注销当前管理会话。
- `404 not_found`：Runtime 未启用管理能力；`404 worker_not_found`：节点不存在。
- `409 worker_registration_changed` / `worker_offline` / `worker_heartbeat_expired`：Drain 并发/状态冲突，展示明确原因并刷新详情。
- `500 internal_error`、`503 storage_unavailable`：不推断写操作结果，保留最后可信状态。

## M5.2 任务管理

后端契约变更为零，核对基线为 `61ea482`。依据 [Owner 路由](../runtime/transport/http/handler.go)、[领域类型](../runtime/domain/task.go)、[创建规则](../runtime/application/service.go)、[结果](../runtime/domain/result.go) 和 [流协议](../runtime/transport/http/stream.go)。客户端见 [任务 API](src/api/tasks.ts) 和 [SSE 消费器](src/api/task-events.ts)。

| 端点 | 调用约定 |
| --- | --- |
| GET /health/live、/health/ready | 匿名请求，5 秒限时。200 空正文为健康，503 与网关错误分开提示。 |
| GET /v1/tasks | 传 limit、可选 status 和不透明 cursor。消费 tasks 与 next_cursor。列表按创建时间和 ID 倒序，含身份、版本、状态、尝试数和时间。 |
| POST /v1/tasks | 请求仅含 Agent 类型、版本、Schema、input、config、execution_policy。JSON 正文上限 8 MiB，input 与 config 各 4 MiB。Idempotency-Key 为 UUID，201 表示创建，200 表示复用，409 按 idempotency_conflict 和 task_state_conflict 区分。 |
| GET /v1/tasks/{id} | 校验 task_id，读取执行策略、当前 Attempt、错误码及原始输入配置。按 version 防回退。 |
| POST /v1/tasks/{id}/cancel | 无正文，200 返回当前状态。若无法确认则复查详情。 |
| GET /v1/tasks/{id}/attempts | attempts 按 attempt_number 升序。worker_id、run_id、错误、检查点和起止时间可以缺失。 |
| GET /v1/tasks/{id}/result | 仅 succeeded 请求，读取 task_id、attempt_id、result、created_at。保留 JSON 原文，404 时复查任务。 |
| GET /v1/tasks/{id}/events | events 按 sequence 升序，每批 100 条，after 为排他位置。 |
| GET /v1/tasks/{id}/events/stream | Bearer 与 Accept 为 text/event-stream，首次携带 after，重连时 Last-Event-ID 优先。10 秒握手，45 秒空闲超时，服务端每 15 秒心跳。 |

受保护端点统一绑定会话。401 结束会话，403 和 404 只影响当前资源。任务事件校验 event_id、task_id、sequence、event_type、created_at 和 payload，帧头与正文必须一致。仅连续提交后推进位置，丢弃半帧。事件触发合并刷新，TaskSucceeded、TaskFailed、TaskCancelled 强制复查，不根据 Attempt 结束判定任务终态。

[联调覆盖](tests/e2e/tasks.spec.ts) 与 [验收结果](../docs/acceptance/M5.2验收报告.md) 记录现有契约范围。浏览器不调用 Worker 私有路由。

## M5.1 基础契约（历史）

M5.1 后端契约变更为零。本次核对的 Runtime 基线为 `5adb4ad`，连接客户端为 `1323319`。联调用例见 [Playwright](tests/e2e/console.spec.ts)，结果见[验收报告](../docs/acceptance/M5.1验收报告.md)。

### 验证 Owner

Settings 主动调用 [probeOwner](src/api/runtime.ts)，每次发送一次 `GET /v1/tasks?limit=1`。请求只带一个 `Authorization: Bearer <Owner Token>` 和 `Accept: application/json`，不带请求体、状态筛选或 Cookie。客户端禁用缓存和重定向，接受调用方取消，默认超时 10 秒。

仅接受 HTTP 200 和符合以下结构的 JSON。实际校验见 [Zod 定义](src/api/types.ts)。

```ts
interface OwnerProbeDTO {
  tasks: Array<{ task_id: string; status: string }>
  next_cursor?: string
}
```

空数组有效。每项的两个字符串均须非空，允许额外字段。探测仅返回可用的请求标识，不缓存任务内容，也不据此推算总数。M5.2 分页时保留筛选条件，将服务端返回的 next_cursor 原样作为 cursor 传回。

### 错误与诊断

[传输层](src/api/client.ts) 优先读取 X-Request-ID，缺失时尝试 JSON 中的 request_id。仅接受安全字符并排除含当前令牌的值。[错误映射](src/api/errors.ts) 按状态码筛选已知的 error 字段，未知错误使用固定说明，丢弃原文。

| 响应 | 处理 |
| --- | --- |
| 401 unauthorized、403 forbidden | Unauthorized，清除凭据，分别提示重新认证或核对权限 |
| 400 invalid_task_input、404 task_not_found 或 not_found、409 task_state_conflict | Unavailable，分别检查请求参数、代理路径或服务状态 |
| 5xx | Unavailable，识别 internal_error、storage_unavailable，其他使用 server_error |
| 200 HTML、无效 JSON 或结构不符 | Unavailable，标记 invalid_response |
| 网络错误、重定向受阻、超时 | 状态码记 0，分别归入 network 或 timeout，可手动重试 |
| 主动取消 | 状态码记 0，归入 cancelled，静默回到 Disconnected |

这些状态仅描述连接探测。后续业务请求的局部权限错误和资源冲突由所属页面处理。

### 服务端依据

- [HTTP Handler](../runtime/transport/http/handler.go) 解析 Bearer、确定 Owner 并校验列表参数。[分页服务](../runtime/application/service.go)、[任务结构](../runtime/domain/task.go) 和 [MySQL 查询](../runtime/infrastructure/mysql/query.go) 定义分页格式、任务字段和空集合行为。
- [Runtime 入口](../cmd/agentscope-runtime/main.go) 提供迁移与监听命令。测试进程用 [GET /health/ready](../runtime/transport/http/stream.go) 等待服务，页面只请求受保护的任务列表。
- 本阶段不访问 Worker 路由和 SSE。全局统计、管理权限与观测接口需要在对应阶段单独评审。
