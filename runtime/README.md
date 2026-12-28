# AgentScope Runtime 新手与开发指南 

这份指南会从最基础的“怎么把服务跑起来”开始，一步步带你启动后台、拉起打工节点、发第一个任务、看实时日志；后面还整理了写自定义 Agent、监控运维、协议查表和底层原理。你可以按需要从头照着做，也可以直接跳到你关心的章节。

> **如果你是从 M4.4 老版本升级过来的（先看这句！）**
> 请务必先执行 Runtime 数据库迁移 `005_delivery`，然后再升级 Runtime 服务和 Worker。M3 记录库不需要新增表，已有的 Agent 也可以继续从头执行。

---

## 0. 先花 1 分钟搞懂：整套系统是怎么配合的？

别被后面的专业词吓到，先把这几个核心角色翻译成人话：

| 名词 | 大白话理解 |
| --- | --- |
| **Runtime（运行时）** | **前台大管家**。负责收任务、记账到 MySQL 数据库、管调度、推消息。它自己不直接跑 AI 模型。 |
| **Worker（工作节点）** | **后台打工仔**。独立运行的进程，主动找 Runtime 领活，在本地跑真正的 Agent 代码，干完把结果交回去。 |
| **Attempt（执行尝试）** | **某一次干活记录**。一个任务可能失败重试好几次，每次被 Worker 领走执行就叫一次 Attempt，并对应创建一个 **SDK Run**。 |
| **三种令牌（Token）** | 系统有 3 种“门禁卡”，**彼此严格隔离、绝不能混用**：<br>• **Owner 令牌**：给任务发起人用，管自己的任务；<br>• **Worker 令牌**：给打工仔进程用，用来领活交差；<br>• **Operator 令牌（可选）**：给运维管理员用，用来看 Worker 监控或让 Worker 停接新活。 |
| **租约（Lease）& Fencing Token** | 打工仔领到活后会拿到一张“限时工作证（租约）”，干活期间不停续期；如果它突然死机，工作证过期后别人就会接手。**Fencing Token** 是每次领活递增的防重编号，防止死机后又复活的老打工仔乱写结果。 |
| **Outbox（发件箱）** | 任务每发生一步变化，Runtime 会顺手在数据库“发件箱”记一笔，再由后台悄悄推送给订阅者（如 SSE），保证不丢通知。 |
| **Checkpoint（快照/存档点）** | 就像打游戏存档。长任务跑一半崩了，换个 Worker 可以读档继续，不用重头再跑。 |

**怎么读这篇指南最省时间？**
- **只想先跑通体验**：看 **第 1 → 2 → 3 → 4 节** 就够了。
- **想接入自己写的 Agent**：继续看 **第 5 节**。
- **运维部署 / 查接口文档 / 看底层设计**：按需翻 **第 6 → 7 → 8 → 9 节**。

---

## 1. 第一步：启动 Runtime（后台大管家）

### 准备工作

1. 安装 **Go 1.27**；
2. 准备好一个 **MySQL 8.0**，并且**提前建好一个数据库**（例如 `agentscope_runtime`）。

### 启动命令

在**仓库根目录**打开一个 PowerShell 窗口，把下面命令里的 MySQL 用户名、密码和库名换成你自己的，然后复制执行（示例令牌只用于本机试玩）：

```powershell
$env:AGENTSCOPE_RUNTIME_DSN = 'user:password@tcp(127.0.0.1:3306)/agentscope_runtime'
$env:AGENTSCOPE_RUNTIME_TOKENS = '{"demo-token":"team-a"}'
$env:AGENTSCOPE_WORKER_TOKENS = '{"worker-token-a":"worker-a","worker-token-b":"worker-b"}'
go run ./cmd/agentscope-runtime -migrate
go run ./cmd/agentscope-runtime -listen 127.0.0.1:8080
```

> **这几行都在干嘛？**
> - `AGENTSCOPE_RUNTIME_DSN`：告诉 Runtime 去哪连 MySQL。
> - `AGENTSCOPE_RUNTIME_TOKENS`：配“Owner 令牌 → 团队/所有者 ID”的对照表（这里 `demo-token` 代表 `team-a`）。
> - `AGENTSCOPE_WORKER_TOKENS`：配“Worker 令牌 → Worker ID”的对照表（这里提前给两个打工仔配好门禁卡）。
> - `-migrate`：建表/升级表结构。
> - `-listen`：真正启动服务，默认监听本机 `127.0.0.1:8080`。

### 几个必看常识

- **建表和运行是分开的**：跑 `-migrate` 的数据库账号需要建表权限；平时跑服务的进程只需要读写 Runtime 表的权限即可。
- **改令牌要重启**：令牌映射只在服务启动时加载一次，改完环境变量记得重启进程。
- **怎么安全停机**：按 `Ctrl+C` 或发 `SIGTERM`，服务会先触发最多 **15 秒**的优雅停机，再关闭数据库连接池。
- **上线安全提醒**：对外开放时，前面应由可信入口做 HTTPS（终止 TLS），使用独立生成的高强度随机令牌和权限受限的数据库账号，**千万别把真实密码和令牌提交到 Git**。

---

## 2. 第二步：启动 Worker（干活的打工仔）

Runtime 跑起来后，如果没有 Worker，任务就会一直呆在队列里没人干。

### 先记住 3 条令牌红线

1. 必须在启动 Runtime 前配好 `AGENTSCOPE_WORKER_TOKENS`（上面第 1 步已经配好了）。
2. **绝对不能让 Worker 和 Owner 共用同一个令牌**，否则 Runtime 启动直接报错退出！
3. 如果你省略了 `AGENTSCOPE_WORKER_TOKENS`，Runtime 照样能启动（后台扫描也会照跑），只是只开放 Owner 接口、不允许 Worker 连入。

> **安全提醒**：Worker 可以领取**所有 Owner** 的匹配任务，并能读取任务的输入和配置，所以**只把 Worker 令牌发给你完全信任的进程**！

### 启动命令

**不要关掉第 1 步的窗口！** 新开第二个 PowerShell 窗口，在仓库根目录运行：

```powershell
$env:AGENTSCOPE_WORKER_TOKEN = 'worker-token-a'
$env:AGENTSCOPE_RECORDING_DSN = 'user:password@tcp(127.0.0.1:3306)/agentscope_runtime'
go run ./cmd/agentscope-worker -migrate
go run ./cmd/agentscope-worker -runtime http://127.0.0.1:8080 -concurrency 2 -shutdown-grace 30s
```

> **想亲眼看“打工仔挂了、另一个顶上（故障接管）”？**
> 再新开一个窗口，把上面的 `worker-token-a` 换成 `worker-token-b` 再跑一个就行。注意：**两个并发运行的进程必须用不同身份**。

### 新手常问的两个小问题

- **为什么 Worker 也要跑一次 `-migrate`？跟 Runtime 的有什么区别？**
  - Runtime 的 `-migrate` 建的是**任务调度表**；Worker 的 `-migrate` 建的是 **M3 SDK 的执行记录表**。
  - 本机测试时两个 DSN 指向同一个数据库完全没问题；但**正式部署时**，建议限制 Worker 的数据库账号只能访问 SDK 表，任务状态统一通过 HTTP 汇报给 Runtime。
- **不需要配大模型 API Key 也能跑吗？**
  - 可以！Worker 内置了 [echo](../cmd/agentscope-worker/main.go) 示例 Agent：它用本地模拟模型声明一次工具调用，工具把你的输入原样返回，**无需任何外部模型密钥**。
  - 从 M4.3 开始，Worker 会自动根据本地注册表生成能力清单，已经移除了老版本 M4.2 的 `-agent-type`、`-agent-version`、`-schema-version` 参数。
  - 发任务时还可以传 `config.delay_ms`（允许 `0` 到 `300000` 毫秒，即最多 5 分钟），故意拖慢执行，用来观察超时、取消和接管效果。

---

## 3. 第三步：提交并查询你的第一个任务

**再新开第三个 PowerShell 窗口**，直接整段复制运行。它会帮你发一个 `echo` 任务、查列表、查详情、查执行尝试、等它跑完取结果，最后把任务事件也拉出来看一遍。

> **顺手玩一下防重提交**：把下面发 POST 的那几行原样再跑一遍，因为 `Idempotency-Key` 相同，系统会直接返回刚才建好的那个任务，不会建出第二个！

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

### Owner 任务接口一览表

下面这些接口都需要带上 Owner 的 `Authorization: Bearer <令牌>` 请求头：

| 接口 | 干嘛用的 & 成功返回什么 |
| --- | --- |
| `POST /v1/tasks` | **新建任务**。首次创建返回 `201`，触发幂等重放返回 `200`，都返回任务当前详情 |
| `GET /v1/tasks` | **查任务列表**。返回 `200`、`tasks` 摘要数组和可选的 `next_cursor`。可按 `status` 过滤；翻下一页时传 `cursor`，并保持原来的过滤条件不变 |
| `GET /v1/tasks/{id}` | **查单个任务详情**。返回 `200`，含 `task_id`、版本、状态、时间、完整输入配置和策略（`Owner` 仅在服务端使用，不返回） |
| `POST /v1/tasks/{id}/cancel` | **取消任务**。返回 `200` 和当前详情。还在 `pending` 时直接变 `cancelled`，正在跑时进入 `cancel_requested`，重复取消或已结束的任务保持不变 |
| `GET /v1/tasks/{id}/result` | **取最终结果**。任务成功后返回 `task_id`、`attempt_id`、`result` 和 `created_at`；还没出结果或无权查看返回 `404` |
| `GET /v1/tasks/{id}/attempts` | **查执行尝试记录**。返回 `200`，`attempts` 按尝试编号升序排列；还没被领走时返回空数组 |
| `GET /v1/tasks/{id}/checkpoints` | **查存档点列表**。返回快照元数据，按 `sequence` 升序，支持 `after` 和 `limit`（注意：只返回元数据，不返回业务状态正文） |
| `POST /v1/tasks/{id}/checkpoints/{checkpoint}/select` | **指定下次从哪个历史存档点恢复**。只能在任务处于 `pending` 期间调用，成功返回 `204` |
| `DELETE /v1/tasks/{id}/checkpoints` | **清理快照**。只允许清理已成功、已失败或已取消任务的全部快照及其载荷，成功返回 `204` |
| `GET /v1/tasks/{id}/events` | **分页查历史事件**。返回 `200`，`events` 按 `sequence` 升序；`after` 表示“上一次读到的序号”（**不包含**该序号本身），默认 `0` |

### 调接口前必知的 5 条规则（防踩坑！）

1. **哪些字段必填？默认值是啥？**
   - 必填：`agent_type`、`agent_version`、以及**不能为 `null`** 的 `input`。
   - 默认值：`config` 必须是 JSON 对象（默认 `{}`）；`schema_version` 默认 `1`；执行策略默认优先级 `0`、最多尝试 `3` 次、单次超时 `300` 秒。
   - 可选截止时间：`execution_policy.deadline_at`，须是**未来**的 RFC3339 时间（精度微秒）。
   - *(注：超时、尝试次数和截止时间在本期创建时即冻结，尚无独立后台执行或过期扫描。)*
2. **大小限制与安全校验**
   - 整个创建请求体最大 **8 MiB**，`input` 和 `config` 各自最大 **4 MiB**。
   - 会直接拒掉：重复的 JSON 键、未知顶层字段、客户端自己传 `owner_id`（身份只能来自 Bearer 令牌）。
   - 任务详情里装着原始业务数据，调用端展示和打日志时要注意保密。
3. **防重复提交（`Idempotency-Key` 怎么用）**
   - 可选请求头，最长 **128 字节**，按 Owner 隔离，**区分大小写**。不传的话每次都会建新任务。
   - 有效期 **24 小时**（从首次创建起算）。
   - 服务端会先统一默认值、对象键顺序和空白字符后再比对请求是否一致（数组顺序和数字字面值会保留）。如果**同一个键发了不一样的内容**，返回 `409`；24 小时过期后可以重新绑定。
   - 网络断了、不知道刚才提没提交成功时，**务必带上原键 + 原请求重试**！
4. **列表排序与翻页**
   - 任务列表固定按 `created_at`、`task_id` 倒序排列。
   - 列表和事件的 `limit` 默认都是 `20`，允许范围 `1–100`。分页只保证位置稳定，翻页期间任务本身可能改变状态。
5. **排查问题看响应头和状态码**
   - 每次响应都会带服务端生成的响应头 `X-Request-ID`。
   - 报错 JSON 长这样：`{"error":"task_not_found","request_id":"…"}`（不会把数据库内部原因吐出来）。
   - 常见状态码：`400` 参数错、`401` 没登录/令牌无效、`403` 没权限、`404` 任务不存在或属于别的 Owner、`409` 状态或幂等冲突、`500` 内部错误、`503` 数据库/存储不可用。
   - 服务端日志只记请求编号、Owner、任务编号、路由和状态，**绝不记录你的输入、配置或令牌**。

### Execution Explorer 只读查询接口（M5.4）

以下路径均挂载在现有 Owner Bearer 鉴权下（相对于 `/v1/tasks/{id}`），先校验 Owner 归属与父子关系，跨 Owner、资源不存在或错误父子组合统一返回 `404 task_not_found`，鉴权失败前不访问录制库。

- 可选环境变量 `AGENTSCOPE_RECORDING_READ_DSN`：隔离的只读 SDK 录制库 DSN（读取 `sdk_runs` / `sdk_events`）。未配置时录制查询返回 `disabled` 或 `503 recording_disabled`，不影响 Runtime 就绪探针与任务/Checkpoint/Effect 查询。
- 可选环境变量 `AGENTSCOPE_EXECUTION_PREVIEW_ENABLED`：默认关闭（`false`）。设为 `true` 时开放 `POST /v1/tasks/{id}/execution/preview`，先脱敏再按 16 KiB UTF-8 安全截断返回纯文本，响应带 `Cache-Control: no-store`。
- 从 M5.3 升级需先执行双向迁移 `007_execution_history`（新增 `task_checkpoints.state_bytes`、`task_effects.effect_id` 及 `task_effect_accesses` 访问日志表）。

| 接口（相对于 `/v1/tasks/{id}`） | 说明 |
| --- | --- |
| `GET /execution` | 短只读快照返回 `observed_at`、任务最小摘要（含解析后的 W3C `trace_id`）及按 `attempt_number` 升序的尝试列表（含 `resume_checkpoint_id`、`resumed_at`、`trace_id` 及有效 `current_lease`，不含 `fencing_token`） |
| `GET /attempts/{attemptID}/run` | 支持 `?head_only=true` 轻量窗口探测；核验 `RunStarted` 元数据绑定后，通过 `trace.FromEvents` + `inspect.Describe` 返回受保护的 `run`、`inspect`、`usage` 与固定窗口 `through_sequence` |
| `GET /attempts/{attemptID}/run/events` | 支持 `through_sequence`、`after`、`limit`（1–100，默认 20），按 Recording 序号升序返回事件摘要（超投影预算时降级为有界元数据翻页） |
| `GET /attempts/{attemptID}/run/calls` | 支持 `through_sequence`、`after`、`start_sequence`、`limit`，返回模型与工具调用（含声明来源、索引、流式帧序号与失败阶段） |
| `GET /checkpoints/{checkpointID}` | 返回单条已校验归属的检查点元数据（含 `state_bytes`，不含 `state`），供恢复来源跨页定位 |
| `GET /effects` | 按 `created_at`、`effect_id` 翻页，返回脱敏后的 `business_key_preview`、首写 Attempt、`output_bytes` 及 `access_history_started_at` |
| `GET /effects/accesses`、`GET /effects/{effectID}/accesses` | 按访问序号 `access_seq` 升序返回 `miss` / `created` / `reused` / `hit` 已提交访问记录，支持 `attempt_id` 筛选 |
| `POST /execution/preview` | 按 `resource_type`（`recording_event`/`checkpoint`/`effect`）及白名单 `field` 执行受控预览；默认关闭返回 `403 preview_disabled` |

新增无符号 64 位序号以十进制字符串传输。新增错误码：`403 preview_disabled`、`409 recording_corrupt` / `recording_budget_exceeded` / `window_invalid`、`422 preview_rejected`、`503 recording_disabled` / `recording_unavailable`。

### Observability 运维只读接口（M5.5）

在 `AGENTSCOPE_OPERATOR_TOKENS` 中新增可选权限 `observability:read`（可独立配置，无需授予 `workers:read` 或 `workers:drain`）。

- 可选环境变量 `AGENTSCOPE_PROMETHEUS_URL`：指向内部 Prometheus 服务地址（仅允许 http/https，不含凭据或查询参数）。未配置或不可达时不影响 Runtime 就绪探针与业务执行，仅 `/metrics` 返回 `503 metrics_not_configured` / `metrics_unavailable`。
- 可选环境变量 `AGENTSCOPE_DEPLOYMENT_ENV`（默认 `development`）与 `OTEL_SERVICE_INSTANCE_ID`（默认每进程生成唯一 UUID），写入 OTel 资源属性，便于多 Worker/多 Runtime 区分实例。
- 新增 Outbox 指标 `agentscope.outbox.retries`（按 `Attempts > 1` 领取条目计数）与 `agentscope.outbox.delivery.lag`（仅受 `claim_token` 保护的成功结算提交后按数据库时钟记录 `published_at - created_at` 秒数）。

| 接口 | 所需权限 | 说明 |
| --- | --- | --- |
| `GET /v1/admin/session` | 任意已认证 Operator | 返回 `operator_id` 与 `permissions`，供控制台统一探测权限 |
| `GET /v1/admin/observability/health` | `observability:read` | 返回本实例 `instance_id`、分项依赖健康状态及本实例 `Dispatcher` 轮询进度（初始化/正常/降级/停滞） |
| `GET /v1/admin/observability/snapshot` | `observability:read` | 短只读快照返回同一数据库时间下的 Worker 槽位利用率与 Outbox 分组积压（`pending`/`claimed`/`failed` 与 `undelivered_total`） |
| `GET /v1/admin/observability/metrics?group=...&window=...` | `observability:read` | 固定规则查询 `group`（`tasks`/`attempts`/`workers`/`outbox`/`sse`）与 `window`（`15m`/`1h`/`6h`/`24h`），禁止任意 PromQL，缺失点保留 `null` |

观测健康检查要求 Prometheus 能读取名为 `agentscope-otel-collector` 的抓取目标。Runtime 每次成功采集数据库积压时，用 `agentscope.backlog.sampled_unix_seconds` 上报来源采样时刻。Collector 需保留 `deployment_environment_name` 和 `service_instance_id` 标签。检查按当前部署和 Runtime 实例读取这一时间值，避免把 Collector 重复暴露的旧值当作新数据。采样时间与当前时间偏差超过 45 秒时返回 `metrics_stale`。部署时应同步主机时钟。

Prometheus 查询失败、抓取目标缺失、目标不可达和业务样本缺失分别返回 `metrics_query_failed`、`collector_no_samples`、`collector_unreachable` 和 `metrics_no_samples`，组件状态为 `degraded`。启动后首次采样前短暂缺样是正常现象。观测降级不会改变业务就绪探针。

完整 Docker Compose 演示环境（MySQL 8.0 双库、迁移作业、Runtime、双 Worker、Console 代理与 OTel Collector / Prometheus / Tempo / Grafana）见 [deploy/compose/README.md](../deploy/compose/README.md)。

---

## 4. 第四步：实时盯紧任务动态（SSE 订阅与 Outbox 投递）

不想写 `for` 循环一秒一秒傻刷接口？可以用 **SSE（Server-Sent Events，服务端推送事件流）**，建立一条长连接，任务每走一步，后台直接推给你。

### 怎么用命令行试一把？

用创建任务的那个 Owner 令牌连上去即可：
- 第一次连：在 URL 里传 `after`（比如 `after=0`）；
- 断线重连：在请求头传 `Last-Event-ID`（两者同时传时 **`Last-Event-ID` 优先**）；
- 这两个游标都代表“我已经处理完的任务内序号”，服务端会从**它的下一条**开始推（不包含该序号本身）。

```powershell
# 首次订阅，从第 0 条之后开始收
curl.exe -N -H "Authorization: Bearer demo-token" -H "Accept: text/event-stream" "$url/$id/events/stream?after=0"

# 断线重连，跳过已经处理完的 1 和 2，从 3 开始收
curl.exe -N -H "Authorization: Bearer demo-token" -H "Last-Event-ID: 2" "$url/$id/events/stream"
```

### 客户端接入要点

- **收到的数据长什么样**：SSE 的 `id` 就是序号（`Sequence`），`event` 是事件类型，`data` 跟上面历史事件接口里的单条 `TaskEvent` 一模一样。
- **防丢防重姿势**：请**先处理完业务逻辑，再保存最新的序号**；万一收到重复事件，用全局唯一的 `event_id` 去重。
- **什么时候会断开 / 报错**：任务进入终态并补齐历史事件后，服务端会主动断开连接；未认证返回 `401`，别人的任务返回 `404`。
- **只能看到任务级事件**：想看大模型和工具的详细调用流水，还是要去查 SDK Recording。

### 后台是怎么推的？（网关配置必看）

- Runtime 每次按 **64 条/批** 从 MySQL 读取；本机 Hub 为每个连接只留一个唤醒信号，同时**每秒兜底查一次库**（就算多实例部署或丢了唤醒通知也能自动追上）。
- 连接每 **15 秒**发一次注释心跳，每次写入和刷新最多等 **5 秒**。
- **如果你前面挂了 Nginx 等反向代理**：务必**允许长连接并关闭响应缓冲（buffering）**！

### 了解 Outbox（发件箱）的交付边界

- Runtime 默认把事件发给本机 Hub，你也可以实现 [EventPublisher](ports/outbox.go) 接自己的消息队列或其他消费者。
- `Delivered` 只代表 Publisher 确认收到了，**客户端自己消费到哪了还得客户端自己维护**。
- **投递节奏与重试规则**：
  - 每批最多领 **16 条**，领取权有效期 **30 秒**，单次发布超时 **10 秒**；
  - 不同任务并行投递，**同一任务严格按顺序只投递最早那条未确认的事件**；
  - **注意幂等**：发布刚成功进程就崩了，重启后可能会重复发一次，下游一定要按 `event_id` 去重！
  - 失败后从 **1 秒**开始指数退避，最长等到 **300 秒**；连续失败 **5 次**状态会标成 `failed`，但系统仍会继续重试。
  - 排障请盯数据库 `outbox_events` 表的 `attempts`、`available_at` 和 `last_error` 字段（放心，消息正文和原始异常不会写进 `last_error`）。

---

## 5. 开发者指南：接入自己的 Agent 并加上“断点续传”

> 如果你只是部署或调 API，可以跳过这一节直接看第 6 节。如果你想用 Go 写自己的 AI 智能体并放到 Worker 里运行，看这里！

### 5.1 把你写的 Agent 注册进 Worker

1. 照着 [命令入口](../cmd/agentscope-worker/main.go) 创建一个 `worker.Registry`。
2. 用 `worker.AgentKey`（由 `agent_type`、`agent_version`、`schema_version` 组成）注册你的 `Factory`。调用 `worker.Run` 后，注册表就会冻结，不能再改。
3. 每次领到任务时，Worker 会先调 `Factory.New` 读取冻结配置，再调 `Agent.Execute` 传入任务输入和 [Execution](../worker/registry.go)。
4. 你的 Agent 自己在 `Execute` 里组织循环，通过 `Execution` 调用大模型或工具；**退出前记得关闭流，并等所有并发调用结束**。

#### 报错怎么写才靠谱？

- 如果遇到**明确可以重试**的错误：请返回 `*worker.AgentError` 并把 `Retryable` 设为 `true`。
  - `Message` 会直接进 Owner 的尝试历史里被用户看到，所以**只写可公开的简短摘要**；
  - 敏感或内部报错细节放在 `Cause` 里，它只留在进程内，不会传出去。
- 普通错误默认**不重试**；网络超时和 SDK 记录不可用会自动建议重试。最终要不要重试，由 Runtime 结合“用户有没有取消、有没有过截止时间、还有没有剩余次数”做最后决定。

#### 进程要退出时怎么配合？

- Worker 收到退出信号后会立刻停领新活并请求排空（drain），在关闭宽限期内让手头任务跑完；如果超期了就会取消 `ctx` 并释放执行权。
- 你的 Agent 代码**必须老实响应 `ctx.Done()`**！Worker 最多额外等 **2 秒**让 Agent 返回，没法强杀无视取消信号的 Go 协程。
- **重要前提**：系统提供的是**至少一次执行（at-least-once）**，外部写操作（发通知、扣费、写三方库等）请务必自己做好去重。

### 5.2 给长任务加上“存档/读档”（保存与恢复业务状态）

怕任务跑了半小时突然断电白干？你可以在每个明确的业务边界把完整状态存下来。

下面这段代码放在你的 `Execute` 里（`e` 是 Worker 传进来的 `*worker.Execution`）：
- **第一次跑**：`e.Checkpoint().Resume()` 返回 `nil`。
- **故障重跑 / 读档**：`Resume()` 返回本次 Attempt 启动时选定的那份存档的独立副本。
- *(注意：`Latest()` 会去查数据库当下最新的快照，可能和你人工指定的历史恢复点不同。)*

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

#### 存档与读档的硬性规则

- **保存（Save / SaveWithID）**：
  - `Save` 会为每次逻辑保存生成一个请求 ID，网络抖动重传时自动复用；如果你需要跨多次方法调用自己控制重试，请用 `SaveWithID`（同一次 Attempt 内，同一个 ID 只能对应同一份状态）。
  - 存进去的状态必须是非 `null` 的 JSON，规范化前后都不能超过 **1 MiB**。
  - Runtime 会在任务行锁里分配递增序号（跨 Attempt 持续递增），并严格校验 Worker、当前 Attempt、令牌和租期。
  - 如果发现最新存档载荷丢了或摘要对不上，会直接报 `checkpoint_corrupt`，**绝不偷偷回退到旧存档糊弄过去**。
- **恢复与清理**：
  - 默认读最新的存档；想“回档”到历史某一步，可以在任务重新排队（`pending`）且没人领走时调 `select` 接口。这个选择一直生效到下次成功保存新快照为止。
  - 每次 `Start` 会固定恢复来源，重复 `Start` 不会改；Attempt 和新 Run 的元数据会记下 `resume_checkpoint_id`，新 Run 的 SDK 事件序号从 `1` 重新开始。
  - 删除/清理快照**不会**删掉 Run、Attempt、任务结果或副作用日志；目前只支持手动显式清理。
- **Agent 升级了，旧存档读不出来怎么办？**
  - Agent 的类型、版本或 Schema 对不上时，默认拒绝恢复。
  - 想把同类型旧版本的存档转成新版：先注册目标 Factory，再调用 [Registry.RegisterMigration](../worker/checkpoint.go) 注册来源版本、目标版本和转换函数。转换只影响本次读出的状态，元数据保留原生产者版本；任务定义依然冻结，注册迁移不会改变调度目标。

#### 外部操作怎么防重复干两次？（Effects 副作用记账）

存档只能恢复内存状态，**撤销不了你发出去的邮件或扣掉的钱**！对这类会产生外部副作用的步骤，按“先查再干、干完记账”两步走：

1. 动手前先查：`e.Effects().Lookup(ctx, key)`，看看以前是不是已经确认干成功过了；
2. 真干成功后立刻记账：`e.Effects().Record(ctx, key, output)`。

- `key` 在同一任务的所有 Attempt 间共享，必须能唯一代表“干了什么操作 + 具体参数”；同一个 key 写入不同结果会冲突报错。
- 副作用日志和存档快照相互独立——回档到历史快照**不会**撤销已经干过的外部操作。
- 极端情况下（并发调用，或刚调完外部接口还没来得及记账就崩溃），仍然需要外部系统本身支持幂等。

#### 动手实验：亲眼见证跨进程“接力恢复”

想亲手试一下“Worker A 干一半死了，Worker B 读档接着干完”？按下面做（**仅限测试环境！**）：

1. 按第 2 节启动两个不同身份的 Worker（`worker-token-a` 和 `worker-token-b`）；
2. 换一个新的 `Idempotency-Key` 提交 `echo` 任务，把 `config` 改成 `{"checkpoint":true,"delay_ms":90000}`（示例会在工具调用完后立刻存档，然后故意傻等 90 秒）；
3. 调 `GET /v1/tasks/{id}/checkpoints` 确认存档已经提交成功；
4. 直接把正在跑任务的那个 Worker 进程强行杀掉（`Ctrl+C` 或杀进程）；
5. 等租约过期后，另一个 Worker 会接手，直接读取刚才存好的输出并完成任务！对照 `attempts` 返回的两个 `run_id`，就能看到第二次执行彻底跳过了模型和工具调用。

---

## 6. 运维与监控：健康检查 & OpenTelemetry

### 6.1 两个免令牌健康检查探针

这两个接口**不需要带任何令牌**，只返回 HTTP 状态码，适合挂在 K8s 或负载均衡的探针上：

- `GET /health/live`：返回 `200` 表示进程活着、能响应。
- `GET /health/ready`：检查运行上下文、MySQL 连通性和迁移字段；不可用时返回 `503`。
  - *(注：所有 Worker 离线**不会**导致 Runtime 失去就绪状态。)*

### 6.2 接入 OpenTelemetry（链路追踪 & 指标）

在分别启动 Runtime 和 Worker 前，配好下面这个环境变量，指向支持 **OTLP/HTTP** 的 Collector 基地址（程序会自动在后面拼 `/v1/traces` 和 `/v1/metrics`）：

```powershell
$env:OTEL_EXPORTER_OTLP_ENDPOINT = 'http://127.0.0.1:4318'
```

- 没配这个变量，或者设了 `OTEL_SDK_DISABLED=true`，就不启用导出。导出全是异步的，绝不参与或卡住业务提交。
- **链路追踪（Traces）**：
  - 服务名分别是 `agentscope-runtime` 和 `agentscope-worker`。
  - 遵循 W3C `traceparent` 和 `tracestate`（不保存 Baggage）。
  - 每次 Attempt 开启一条独立 Trace，自动链接任务提交 Span 和可用的上一次 Attempt Span；SDK Run、模型、工具和快照操作都在 Attempt 下追踪。HTTP 日志里带 `trace_id` 和 `span_id`，方便把日志和链路串起来查。
- **监控指标（Metrics）**：
  - 所有指标统一以 `agentscope.` 开头，**不使用业务 ID 当标签**（避免基数爆炸）。
  - **盯积压**：看 `tasks.pending`、`outbox.pending`、`outbox.oldest_pending_age`。
    > **多实例避坑**：如果多个 Runtime 共享同一个数据库，画监控面板时请按实例取**最大值（max）**，别求和，否则会把同一份积压重复算好几遍！
  - **查故障**：用 `worker.executing`、`attempt.duration`、`scheduler.lease_lost`、`sse.active`、`sse.backfilled`、`sse.slow_consumers` 定位执行、租约和长连接问题。
  - 想用 Prometheus 抓取？让 Collector 把 OTLP 指标转换成 Prometheus 抓取端点即可。

---

## 7. 协议与管理 API 速查表

> 平时用不到可以略过，写自定义 Worker 或对接运维管理平台时再来查。

### 7.1 Worker HTTP 协议（Worker 与 Runtime 的通信接口）

以下路径均以 `/v1/worker` 开头，身份全部取自认证信息。除了第一个查自己用 `GET`，其余全是 `POST`。

| 路径 | 请求内容与行为说明 |
| --- | --- |
| `GET /v1/worker` | 查询自身状态和能力清单，**不会**更新心跳 |
| `/register` | 提交 `{"max_concurrency":2,"capabilities":[{"agent_type":"echo","agent_version":"1","schema_version":"1"}]}`。重新注册会覆盖能力并把状态恢复为 `active` |
| `/heartbeat`、`/drain` | 返回当前 Worker 状态。进入排空（`drain`）后拒绝分配新任务，但允许手头已有任务继续续租 |
| `/claims` | **领活**。每次新领取用一个新的 UUIDv7 当 `Idempotency-Key`。领到返回 `200`（带 `task`、`attempt` 和 `lease`），没匹配活或并发已满返回 `204`。响应丢了用原键重试，原租约已失效则返回 `409` |
| `/attempts/{id}/start`、`/renew` | 提交 `{"fencing_token":1}`（值以领取结果为准）。首次 `start` 把状态从 `leased` 改为 `running`；`renew` 续租只对运行中的有效 Attempt 开放 |
| `/attempts/{id}/release` | 提交 `fencing_token`，成功返回 `204`。若用户已取消则任务变 `cancelled`，否则本次尝试计为失败并按剩余次数重排 |
| `/attempts/{id}/run` | 提交 `fencing_token` 和 `run_id`，执行前绑定独立的 SDK Run。下面几个终态接口都会沿用这两个字段 |
| `/attempts/{id}/complete` | 额外提交 `result`（有效 JSON，原始和规范化大小都不能超 `1 MiB`） |
| `/attempts/{id}/fail` | 额外提交 `"error":{"code":"rate_limited","message":"retry later","retryable":true}`。如果 SDK 根本没启动起来，可以省略尚未绑定的 `run_id` |
| `/attempts/{id}/cancel` | 确认用户已经发起的取消请求，**不能**拿它主动放弃任务 |
| `/attempts/{id}/checkpoints/save` | 提交 `fencing_token`、`request_id` 和 `state`，返回 checkpoint 元数据 |
| `/attempts/{id}/checkpoints/load` | 提交 `fencing_token`，默认返回最新快照；也可以传 `checkpoint_id` 指定本任务的历史快照 |
| `/attempts/{id}/effects/record` | 提交 `fencing_token`、`effect_key` 和 `output`，记录已完成的外部操作 |
| `/attempts/{id}/effects/lookup` | 提交 `fencing_token` 和 `effect_key`，查之前有没有记过结果 |

#### 终态提交、心跳续租与超时回收怎么运作？

- **终态提交（幂等与重试）**：成功统一返回 `204`。Runtime 会记下操作类型和规范化请求摘要——同一身份、Attempt、令牌重放相同结果仍返回 `204`，发了不同结果返回 `409`；没提交过结果的过期旧租约禁止写入。网络断开或服务端报错时，Worker 会拿着同一份提交不断重试，最长 **12 秒**。
- **心跳与续租节奏**：
  - 租约有没过期，一切以**数据库时间**为准。
  - 默认租期 **30 秒**（如果任务的截止时间更早，以截止时间为准）。
  - Worker 每 **10 秒**发一次心跳，每 **2 秒**给运行中的 Attempt 续一次租。
  - 超过 **45 秒**没收到心跳时，后台每 **5 秒**扫一次把它标成 `offline`（离线后得重新注册）。**注意**：心跳不会延长租约，离线也不会提前抢走正在执行的任务。
- **超时回收器**：
  - 每秒扫一次，锁住任务后复核当前 Attempt、Worker、令牌和有效期（锁冲突留到下一轮）。
  - 租约过期的 Attempt 变 `lost`，还有剩余次数的任务重新回队列；超次数或超截止时间的任务直接变 `failed`（分别记 `max_attempts_exceeded` 和 `task_deadline_exceeded`）。
  - **用户取消优先**：正在跑的 Worker 下次调 `start` 或 `renew` 时会收到 `409`，收到后主动释放执行权。
  - 单次执行超时会记 `attempt_timeout`（有剩余次数仍可重试）。失去租约后 Worker 会取消 Agent 上下文，由 Runtime 回收。

---

### 7.2 Worker 管理 API（M5.3，给运维人员用的）

在启动 Runtime 时配上可选环境变量 `AGENTSCOPE_OPERATOR_TOKENS` 即可开启（同样跟 Owner、Worker 令牌严格隔离）：

```powershell
$env:AGENTSCOPE_OPERATOR_TOKENS = '{"op-read-token":{"operator_id":"ops-viewer","permissions":["workers:read"]},"op-drain-token":{"operator_id":"ops-admin","permissions":["workers:read","workers:drain"]}}'
```

#### 权限与安全红线

- 只允许两种权限：`workers:read` 和 `workers:drain`；给谁配了 `workers:drain`，就**必须同时给 `workers:read`**。
- 启动时会直接拒绝：空对象、重复键、空身份、未知/重复权限、或者与 Owner/Worker 重叠的令牌。
- **不配就不挂载**：如果没设 `AGENTSCOPE_OPERATOR_TOKENS`，访问 `/v1/admin` 及 `/v1/admin/*` 会直接回 `404 {"error":"not_found","request_id":"..."}`，绝不会掉进 Owner 路由。
- 没带或带错 Operator 凭证返回 `401 unauthorized`（附 `WWW-Authenticate: Bearer`）；权限不够返回 `403 forbidden`。所有请求先鉴权再碰数据库。
- 时间统一为带时区的 RFC 3339（微秒精度）。分页 `limit` 默认 `20`、范围 `1–100`，游标是绑定了资源和筛选条件的不透明字符串，没有下一页时省略 `next_cursor`。

#### 管理接口列表

| 方法与路径 | 所需权限 | 输入与响应 |
| --- | --- | --- |
| `GET /v1/admin/worker-summary` | `workers:read` | 返回 `observed_at`、`total`、`active`、`idle`、`busy`、`draining`、`unavailable`、`permissions`。满足 `total = active + draining + unavailable`、`active = idle + busy` |
| `GET /v1/admin/workers` | `workers:read` | 可选 `status`（`active`/`draining`/`offline`）、`agent_type`、`limit`、`cursor`。返回 `observed_at`、`workers`、`next_cursor?`，按 `worker_id` 升序 |
| `GET /v1/admin/workers/{workerID}` | `workers:read` | 返回 `observed_at`、`worker`（完整摘要）、`leases`（有效租约列表，`expires_at > observed_at`） |
| `GET /v1/admin/workers/{workerID}/attempts` | `workers:read` | 可选 `limit`、`cursor`。按 `created_at`、`attempt_id` 倒序返回 `attempts`、`next_cursor?`，覆盖同一 Worker ID 的历次注册 |
| `GET /v1/admin/workers/{workerID}/heartbeats` | `workers:read` | 可选 `limit`、`cursor`。按 `received_at`、序号倒序返回 `heartbeats`、`next_cursor?`、`retention_seconds`、`collection_started_at` |
| `POST /v1/admin/workers/{workerID}/drain` | `workers:drain` | 请求体只接受 `{"expected_registration_id":"..."}`。成功返回 `200`、`observed_at`、`worker`、`changed`（如果本来就在 `draining`，`changed` 为 `false`） |

#### 返回字段白名单（以及绝不泄露什么）

- **`WorkerSummary`**：`worker_id`、`registration_id`、`status`、`registered_at`、`last_heartbeat_at`、`heartbeat_expired`、`max_concurrency`、`active_lease_count`、`capabilities`（`{agent_type, agent_version, schema_version}[]`）。
- **`LeaseSummary`**：`task_id`、`attempt_id`、`expires_at`。
- **`AttemptSummary`**：`task_id`、`attempt_id`、`attempt_number`、`status`、`created_at`，可选 `run_id`、`started_at`、`finished_at`、`error_code`。
- **`HeartbeatSample`**：`received_at`、`registration_id`、`registered_at`、`status`。
- **绝对禁止返回**：`owner_id`、任务内容、`error_message`、任何凭证、`claim_id`、`fencing_token` 或可执行租约对象。

#### 错误码约定与示例

错误码：`400 invalid_request`、`401 unauthorized`、`403 forbidden`、`404 not_found` / `worker_not_found`、`409 worker_registration_changed` / `worker_offline` / `worker_heartbeat_expired`、`500 internal_error`、`503 storage_unavailable`。

```json
// GET /v1/admin/worker-summary -> 200
{
  "observed_at": "2026-12-25T10:00:00.123456Z",
  "total": 2,
  "active": 1,
  "idle": 0,
  "busy": 1,
  "draining": 1,
  "unavailable": 0,
  "permissions": ["workers:read", "workers:drain"]
}

// GET /v1/admin/workers (空集合) -> 200
{
  "observed_at": "2026-12-25T10:00:00.123456Z",
  "workers": []
}

// POST /v1/admin/workers/worker-a/drain -> 403 (只读操作员)
{"error": "forbidden", "request_id": "0195..."}

// POST /v1/admin/workers/worker-a/drain -> 409 (注册批次已变更)
{"error": "worker_registration_changed", "request_id": "0195..."}
```

---

## 8. 给看源码的人：架构设计与数据库存储

- **代码分层**：[HTTP](transport/http/) 负责解析身份与 DTO → [应用服务](application/) 负责组织事务并调用 [状态机](domain/) → [端口](ports/) 隔离 [MySQL](infrastructure/mysql/) 具体实现。Runtime 本身不依赖 SDK 的调用流程。
- **Worker 领活怎么防撞车**：先锁 Worker，再按优先级降序、创建时间和 ID 升序，用 `SKIP LOCKED` 挑出能力完全匹配的任务。任务、Attempt、递增令牌、租约、事件和 Outbox 在**同一个事务**里提交。`TaskEvent` 与 SDK 的 `ExecutionEvent` 互相独立。
- **创建任务与幂等实现**：先用 `(Owner, Idempotency-Key)` 复合主键占位；并发撞车时走 MySQL 无变化更新并锁住原记录，在锁内比较请求摘要和有效期。新任务、冻结定义、`TaskCreated`、待投递 Outbox 和幂等记录同事务提交。任务 ID、事件 ID 和 Outbox ID 均采用 **UUIDv7**。普通 JSON 按规范化字节保存（防止数据库改动高精度数字）；输入和配置合计超过 **64 KiB** 时，会自动转存到独立的 `task_payloads` 表（共用事务，暂未接对象存储）。
- **取消与事件落库**：取消在 Owner 条件下锁任务，按旧状态和版本号更新（受影响行数必须为 `1`）。所有写事件的路径都先拿任务行锁，在锁内按任务分配下一个序号，再写独立 Outbox。查历史只验归属，不加载大载荷。如果取消请求先提交，后面才到的成功或失败一律按取消结算，不保存输出。
- **结果与 SDK 记录**：成功结果保留数字字面量，以规范化 JSON 字节写入 `task_results`，与 Attempt、任务状态、租约删除、事件和 Outbox 同事务提交。SDK 记录由 Worker 单独写库，Run 元数据含 `task_id`、`attempt_id` 和 `worker_id`；进程崩溃后，可以按 `attempts` 返回的 `run_id` 查看已经落库的那部分事件。
- **数据库迁移管理**：[迁移](infrastructure/mysql/migrations/) 使用独立的 `runtime_schema_migrations` 版本表，与 Recording 共用迁移执行代码。Recording 用独立的 `recording_schema_migrations` 和 `001_sdk` 空库基线，切换时记得一起更新配套实验库。服务运行时绝不自动执行迁移，也不执行 `down` 回滚。

---

## 9. 跑一遍全套自动化验证测试

在仓库根目录执行：

```powershell
# 1. 不连 MySQL，先跑纯单元测试
go test ./worker ./runtime/... ./cmd/agentscope-runtime ./cmd/agentscope-worker

# 2. 填上专用空测试库，开竞态检测跑全量真实集成测试
$env:AGENTSCOPE_RUNTIME_TEST_DSN = 'user:password@tcp(127.0.0.1:3306)/runtime_test'
go test -race -count=1 -v ./worker ./runtime/...
```

### 跑测试前注意这 3 件事

1. **务必用独立空测试库**：千万别填业务库！测试会写入合成任务，还会故意主动断开自己的事务连接。如果不设 `AGENTSCOPE_RUNTIME_TEST_DSN`，测试会自动跳过真实 MySQL 用例。
2. **CI 都校验了啥**：Linux CI 使用 MySQL 8.0，重点校验 `TestRuntimeMySQL`、`TestSchedulerMySQL`、`TestExecutionMySQL`、`TestCheckpointMySQL`、`TestOutboxMySQL`、`TestStreamMySQL` 和 `TestWorkerProcesses` 全部通过。
3. **测试里干了挺猛的事（别被吓到）**：进程测试会真的编译 Worker、故意丢弃领取和结果响应模拟断网、强杀一个子进程并实打实等真实租约过期和接管；测试内置了 OTLP/HTTP 接收端来解码实际导出数据并模拟拒收，**不需要你额外启动外部 Collector**。
