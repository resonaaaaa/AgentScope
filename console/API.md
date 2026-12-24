# Console 使用的 Runtime 契约

M5.1 后端契约变更为零。本次核对的 Runtime 基线为 `5adb4ad`，连接客户端为 `1323319`。联调用例见 [Playwright](tests/e2e/console.spec.ts)，结果见[验收报告](../docs/acceptance/M5.1验收报告.md)。

## 验证 Owner

Settings 主动调用 [probeOwner](src/api/runtime.ts)，每次发送一次 `GET /v1/tasks?limit=1`。请求只带一个 `Authorization: Bearer <Owner Token>` 和 `Accept: application/json`，不带请求体、状态筛选或 Cookie。客户端禁用缓存和重定向，接受调用方取消，默认超时 10 秒。

仅接受 HTTP 200 和符合以下结构的 JSON。实际校验见 [Zod 定义](src/api/types.ts)。

```ts
interface OwnerProbeDTO {
  tasks: Array<{ task_id: string; status: string }>
  next_cursor?: string
}
```

空数组有效。每项的两个字符串均须非空，允许额外字段。探测仅返回可用的请求标识，不缓存任务内容，也不据此推算总数。M5.2 分页时保留筛选条件，将服务端返回的 next_cursor 原样作为 cursor 传回。

## 错误与诊断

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

## 服务端依据

- [HTTP Handler](../runtime/transport/http/handler.go) 解析 Bearer、确定 Owner 并校验列表参数。[分页服务](../runtime/application/service.go)、[任务结构](../runtime/domain/task.go) 和 [MySQL 查询](../runtime/infrastructure/mysql/query.go) 定义分页格式、任务字段和空集合行为。
- [Runtime 入口](../cmd/agentscope-runtime/main.go) 提供迁移与监听命令。测试进程用 [GET /health/ready](../runtime/transport/http/stream.go) 等待服务，页面只请求受保护的任务列表。
- 本阶段不访问 Worker 路由和 SSE。全局统计、管理权限与观测接口需要在对应阶段单独评审。
