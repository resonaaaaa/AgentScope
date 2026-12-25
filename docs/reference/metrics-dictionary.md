# AgentScope 指标字典与统一计算口径（M5.5）

本文冻结 AgentScope Runtime、Worker、OTel Collector、Prometheus、Grafana 与 Console 共用的指标契约，避免不同消费端各自推导名称或聚合方式导致口径不一致。

## 1. 资源标签与过期策略

- 每个 Runtime 与 Worker 进程在启动时通过 `internal/telemetry.BuildResource` 固定注入三个有界资源属性：
  - `service.name`：`agentscope-runtime` 或 `agentscope-worker`
  - `service.instance.id`：每进程唯一 UUID（可用 `OTEL_SERVICE_INSTANCE_ID` 覆写）
  - `deployment.environment.name`：部署环境标识（可用 `AGENTSCOPE_DEPLOYMENT_ENV` 配置，默认 `development`）
- 严禁将 `owner_id`、`task_id`、`attempt_id`、`run_id`、`trace_id`、`effect_key` 或凭证写入指标标签。
- OTel Collector 的 Prometheus Exporter 开启 `resource_to_telemetry_conversion: enabled` 并设置 `metric_expiration: 30s`，异常退出的 Worker 超过 30 秒未导出新样本即自动从采集端点移除，不再长期污染 `worker.active` 或 `worker.executing`。
- 进程启动后立即调用 `InitRuntimeCounters` / `InitWorkerCounters` 预注册已知计数器（初始值 `0`），避免尚未出现失败或取消事件时序列完全缺失。

## 2. 窗口与步长约定

| 窗口 (`window`) | 图表步长 (`step_seconds`) | 速率窗口 (`RW`) | 过期判定阈值 (`stale`) |
| --- | ---: | --- | --- |
| `15m` | `15` | `60s`（覆盖 ≥ 4 个 5s 抓取周期） | `60s` |
| `1h` | `30` | `60s` | `90s` |
| `6h` | `120` | `240s` | `360s` |
| `24h` | `300` | `600s` | `900s` |

## 3. 序列状态五态语义

| 状态 | 含义 | 前端展示约定 |
| --- | --- | --- |
| `ok` | 查询成功且最新有效样本位于新鲜度阈值内 | 正常绘制折线，缺失点保留 `null` 断点 |
| `stale` | 存在历史有效样本，但最新样本距窗口末端超过新鲜度阈值 | 保留历史折线并显式标注“样本已过期” |
| `no_data` | 查询成功但窗口内无有效样本（含成功率分母为 0） | 显示无样本，绝不伪造 0 |
| `error` | 单条序列查询失败 | 保留同组其他序列，该序列标注读取失败 |
| `not_configured` | Runtime 未配置 `AGENTSCOPE_PROMETHEUS_URL` | 健康状态标 `not_configured`，`/metrics` 返回 `503 metrics_not_configured` |

## 4. 指标明细与共享聚合规则

| 逻辑名称 | 原始 OTel 名称 | Prometheus 实际名称 | 类型 | 单位 | 聚合与多实例去重规则 | 缺失值处理 |
| --- | --- | --- | --- | --- | --- | --- |
| `tasks.throughput` | `agentscope.tasks.{completed,failed,cancelled}` | `agentscope_tasks_{completed,failed,cancelled}_total` | Counter | `tasks/s` | `sum(rate({__name__=~"agentscope_tasks_(completed\|failed\|cancelled)_total"}[RW]))`（先按实例求速率再求和） | 单个终态缺失不影响其余终态；全部缺失返回 `no_data` |
| `tasks.created_rate` | `agentscope.tasks.created` | `agentscope_tasks_created_total` | Counter | `tasks/s` | `sum(rate(agentscope_tasks_created_total[RW]))` | 缺样标 `no_data` |
| `tasks.success_rate` | `agentscope.tasks.{completed,failed}` | `agentscope_tasks_{completed,failed}_total` | Ratio | `ratio` | `(C or 0*F) / ((C or 0*F) + (F or 0*C))`，其中 `C=sum(increase(completed[W]))`、`F=sum(increase(failed[W]))` | 仅在同组另一序列存在时将缺失侧视作 0；全成功=1.0，全失败=0.0，仅取消/双零=NaN(`no_data`) |
| `tasks.pending` | `agentscope.tasks.pending` | `agentscope_tasks_pending` | Gauge | `tasks` | `max(agentscope_tasks_pending)`（共享库按 `max` 去重） | 缺样标 `no_data` |
| `attempts.duration_p50` | `agentscope.attempt.duration` | `agentscope_attempt_duration_seconds_bucket` | Histogram | `s` | `histogram_quantile(0.50, sum by (le) (rate(...[RW])))`（先按桶聚合再算分位） | 无样本返回 NaN(`no_data`) |
| `attempts.duration_p95` | `agentscope.attempt.duration` | `agentscope_attempt_duration_seconds_bucket` | Histogram | `s` | `histogram_quantile(0.95, sum by (le) (rate(...[RW])))` | 无样本返回 NaN(`no_data`) |
| `scheduler.lease_lost` | `agentscope.scheduler.lease_lost` | `agentscope_scheduler_lease_lost_total` | Counter | `events` | `sum(increase(agentscope_scheduler_lease_lost_total[W]))` | 缺样标 `no_data` |
| `workers.active_processes` | `agentscope.worker.active` | `agentscope_worker_active` | UpDownCounter | `workers` | `sum(agentscope_worker_active)`（进程侧参考，槽位利用率以 `/snapshot` 为准） | 缺样标 `no_data` |
| `workers.executing` | `agentscope.worker.executing` | `agentscope_worker_executing` | UpDownCounter | `attempts` | `sum(agentscope_worker_executing)` | 缺样标 `no_data` |
| `outbox.pending` | `agentscope.outbox.pending` | `agentscope_outbox_pending` | Gauge | `events` | `max(agentscope_outbox_pending)`（共享库按 `max` 去重） | 缺样标 `no_data` |
| `outbox.oldest_pending_age` | `agentscope.outbox.oldest_pending_age` | `agentscope_outbox_oldest_pending_age_seconds` | Gauge | `s` | `max(agentscope_outbox_oldest_pending_age_seconds)` | 缺样标 `no_data` |
| `outbox.delivered` | `agentscope.outbox.delivered` | `agentscope_outbox_delivered_total` | Counter | `events` | `sum(increase(agentscope_outbox_delivered_total[W]))` | 缺样标 `no_data` |
| `outbox.failed` | `agentscope.outbox.failed` | `agentscope_outbox_failed_total` | Counter | `events` | `sum(increase(agentscope_outbox_failed_total[W]))` | 缺样标 `no_data` |
| `outbox.retries` | `agentscope.outbox.retries` | `agentscope_outbox_retries_total` | Counter | `events` | `sum(increase(agentscope_outbox_retries_total[W]))`（仅 `Attempts > 1` 领取计数） | 缺样标 `no_data` |
| `outbox.delivery_duration_p95` | `agentscope.outbox.delivery.duration` | `agentscope_outbox_delivery_duration_seconds_bucket` | Histogram | `s` | `histogram_quantile(0.95, sum by (le) (rate(...[RW])))` | 无样本标 `no_data` |
| `outbox.delivery_lag_p95` | `agentscope.outbox.delivery.lag` | `agentscope_outbox_delivery_lag_seconds_bucket` | Histogram | `s` | `histogram_quantile(0.95, sum by (le) (rate(...[RW])))`（仅受 `claim_token` 保护的成功结算记录） | 无样本标 `no_data` |
| `sse.active` | `agentscope.sse.active` | `agentscope_sse_active` | UpDownCounter | `connections` | `sum(agentscope_sse_active)` | 缺样标 `no_data` |
| `sse.events` | `agentscope.sse.events` | `agentscope_sse_events_total` | Counter | `events` | `sum(increase(agentscope_sse_events_total[W]))` | 缺样标 `no_data` |
| `sse.backfilled` | `agentscope.sse.backfilled` | `agentscope_sse_backfilled_total` | Counter | `events` | `sum(increase(agentscope_sse_backfilled_total[W]))`（与 `sse.events` 重叠，不相加） | 缺样标 `no_data` |
| `sse.reconnects` | `agentscope.sse.reconnects` | `agentscope_sse_reconnects_total` | Counter | `events` | `sum(increase(agentscope_sse_reconnects_total[W]))`（按 `Last-Event-ID` 计数） | 缺样标 `no_data` |
| `sse.slow_consumers` | `agentscope.sse.slow_consumers` | `agentscope_sse_slow_consumers_total` | Counter | `events` | `sum(increase(agentscope_sse_slow_consumers_total[W]))` | 缺样标 `no_data` |
| `sse.duration_p95` | `agentscope.sse.duration` | `agentscope_sse_duration_seconds_bucket` | Histogram | `s` | `histogram_quantile(0.95, sum by (le) (rate(...[RW])))` | 无样本标 `no_data` |
