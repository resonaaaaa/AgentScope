# M5.6 压测协议与复现实验

这里约定负载脚本、故障宿主和校验器之间的数据格式。以下目录与参数供后续实现使用。示例只描述一次隔离预试，不会启动负载。

## 批次配置

每次由 scripts 生成独立的 run_id、Compose 项目、Owner 及 Worker 身份。fixtures 提供版本固定的请求体和幂等键清单。示例采用 10 个 Echo 任务，便于逐条核账。

```json
{
  "schema": 1,
  "case": "P06-echo",
  "seed": 1227,
  "path": "direct",
  "topology": { "runtimes": 1, "workers": 2, "slots_each": 1 },
  "load": { "mode": "fixed_count", "tasks": 10, "clients": 2, "delay_ms": 200 },
  "limits": { "max_wall_s": 180, "drain_s": 90, "min_free_gib": 5, "max_outbox": 500 },
  "external_model": false
}
```

正式批次须另填 CPU、内存、数据库连接上限和磁盘配额。direct 经仅绑定回环地址的测试端口访问 Runtime，proxy 走 Console 的 Nginx。控制器检查 Compose 项目标签、目标端口映射、两库名称、部署标识和 Worker 实际身份。任一不符就停止，不对传入的任意 URL 执行故障操作。凭证由进程环境或临时文件注入。k6 禁止把完整 URL、任务 ID 和幂等键作为时序指标标签。

## 执行和采样

| 步骤 | 输入和输出 |
|---|---|
| prepare | 记录版本、镜像摘要、资源上限、时钟偏差和初始表计数。生成 manifest.json 及任务清单，目标样本与预热样本使用不同 Owner |
| warmup | 运行单请求自检和预热。等预热任务与 Outbox 清空，采集一次业务计数和数据库状态 |
| run | k6 请求样本写入 requests.jsonl，Go 订阅端写入 frames.jsonl，控制器写入 timeline.jsonl。每个进程使用独立文件，结束后合并 |
| drain | 停止新增请求，保持执行和订阅。等待终态及投递完成。超时保留未完成清单与最后观测时间 |
| verify | 只读核对 Runtime 与 Recording 库，生成 checks.json。保留差异对应的逻辑序号、任务 ID、Attempt ID 和事件序号 |
| report | 输出逐轮分位数、错误分类、资源曲线、故障时间线、缺失证据及最终判定。原始样本与 profiles 放在仓库外 |

每条记录携带 run_id、phase、UTC 时间及来源进程。业务录制使用 sdk_run_id。请求记录 logical_id、request_no、operation、planned_at、started_at、elapsed_us、status、error_class、task_id。逻辑请求由固定种子和序号确定，重试递增 request_no，沿用幂等键和请求体。保留请求摘要，不落盘认证头、DSN 或业务正文。

SSE 帧记录 subscription_id、connection_no、task_id、cursor_kind、cursor、sequence、event_id、event_type 和 received_at。逐帧解析空行分隔的事件，忽略注释心跳。分别核对 SSE id、data.sequence 与持久化事件。每个订阅先独立查缺口，再按任务汇总。断开前持久化最后已处理序号，用同一游标分别测试请求头及查询参数，包含终态后续读。慢读组暂停消费但不主动关闭连接，记录服务端写失败与客户端断开，两者单独统计。

## 各层的测量位置

| 项目 | 实现约束 |
|---|---|
| P01 | k6 分离创建、查询、列表、取消与冲突。固定并发使用 constant-vus，固定速率使用 constant-arrival-rate，单次迭代仅执行一个目标操作。准备及结果轮询独立计量 |
| P02 | task_attempts 的首次领取与 tasks.created_at 同库相减。按 worker_id 和 claim_id 去重。分别记录 [30 秒租约和 45 秒心跳有效期](../../runtime/domain/scheduler.go)，不能用 Worker 离线时间代替租约过期时间 |
| P03 | [Runtime 连接池](../../runtime/infrastructure/mysql/store.go)默认最多 32 个打开连接、8 个空闲连接。专用测试宿主在同包测试读取 DB.Stats 的 WaitCount、WaitDuration 差值，按每个进程分别采集。MySQL 使用同一窗口的语句摘要增量及锁等待采样 |
| P04 | [Dispatcher](../../runtime/application/outbox.go)每次最多领取 16 条。测试宿主使用相同 Store，启动时先不运行投递循环，通过任务事务生成积压。按任务事件与 outbox_events 的 event_id 对应关系确认行数。注入失败时记录发布次数与结算次数，过期结算不得记成功 |
| P05 | Go 客户端为每个订阅维护独立游标。响应头、首业务事件和终态分开计时。客户端重连耗时从断开到第一条有效补发，空续读单列 |
| P06 | 按唯一任务统计创建到终态。固定的 Echo 延时保留在端到端耗时中，另列排队与各次执行。统计完成吞吐时按终态发生时间分桶，报告成功和失败各自占比 |
| P07 | 控制器记录注入、故障可见、依赖恢复、首次业务成功和积压清空五个时间点。旧 Worker 延迟提交用测试进程控制，证据包括拒绝结果及前后状态摘要 |

## P08 校验与判定

在单独的只读事务中取 Runtime 终态快照，按本轮 Owner 和清单限定范围。Recording 在另一库读取，待写入停止后再核对并分别标注时间，不声称两库拥有同一事务快照。

- 将已提交但未得到响应的请求单列。先查 task_idempotency，再在有效期内按原键复查。复查返回 201 的任务属于复查阶段新建，不能追记为原阶段的成功。唯一受理数等于各终态任务数加未终态数。
- 用 task_leases 关联 tasks 和 task_attempts，检查任务、Attempt、Worker、fencing_token 及有效期。终态不能保留有效租约，task_results 必须属于相同任务的成功尝试。运行中采集租约变化和提交结果，避免最终快照掩盖短暂错误。
- 每个任务从 1 开始检查 task_events.sequence 连续性，并核对 event_id 与 outbox_events 的一一对应。成功清空要求未投递余额为零，重试不增加唯一成功事件数。无法清空时按状态、最早创建时间和剩余退避分组。
- 按 resume_checkpoint_id 关联 task_checkpoints，按 resumed_at 判断实际加载。按 task_effects 和 task_effect_accesses 核实首写与再次命中。按 Attempt 的 run_id 对照 Recording 的元数据及结束事件，异常缺尾与串写分列。
- 分位数使用原始耗时排序后取第 ceil(p × N) 个样本，N 为零时留空。超时按观测截止值另列，成功延迟不得代表全部请求。汇报计划迭代、未发出、实际请求、预期拒绝、意外失败和未知结果。意外失败率的分母为实际发出的请求数，含超时。

校验器区分通过、正确性失败、实验无效和未完成。跨 Owner、重复有效执行、旧令牌写入或串写立即停止。发生器过载、输入未达计划或关键证据缺失不能发布基线。遇到安全上限先停止生产并保留证据，完成核查后只清理本批次资源。
