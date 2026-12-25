# Console 使用的 Runtime 契约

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
