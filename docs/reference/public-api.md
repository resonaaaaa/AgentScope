# M3 公共 API 与兼容范围

新项目从 [两轮 Agent](../../examples/custom-agent/) 开始。包路径均相对 `github.com/resonaaaaa/AgentScope`。在检出目录运行 `go doc ./agentscope.Run` 和 `go doc ./agentscope.Scope` 查看完整签名。[外部消费用例](../../testdata/consumer/) 负责验证导入、类型和错误身份。

## 执行与扩展

| 包 | 推荐入口 | 边界 |
| --- | --- | --- |
| agentscope | NewScope、Scope.StartRun、Run.Finish、Scope.Close | Scope 可并发共享，创建时冻结 ToolRegistry 副本。活动 Run 阻止 Close，Close 可重复，注入的 Recorder、Reader 和 Observer 均由调用者管理 |
| agentscope | Run.ModelCall、StreamModelCall、ExecuteTool、ExecuteToolDirect | 用 ModelExecutor、StreamingModel、ToolExecutor 接入自有实现。ToolRegistry 实现 ToolExecutor。旧 Model.Generate 和顺序装饰器保留用于 v1 |
| provider/deepseek | NewClient、NewAdapter | Adapter 支持同步和流式执行。调用者管理 HTTP 客户端，使用 HTTPS，密钥从进程配置注入。非流式响应上限 8 MiB |
| integrations/eino | ContextWithRun、ContextWithModelInvocationKey、NewChatModel、NewToolsNode | 可选模块。流合并须保留模型引用，工具节点使用同步 InvokableTool。见[限制](../../integrations/eino/docs/limitations.md) |
| observability/otel | asotel.New、agentscope.NewScopeWithObserver | 可选模块。应用负责入站提取、出站传播、采样和导出。先等调用与 Run 结束，关闭 Scope 后再限时刷新并关闭 Provider。见[指南](../../observability/otel/README.md) |

每个 Run 只允许一个 Finish 获得收尾权。活动操作或非法 Outcome 会拒绝本次 Finish，可以修正后重试。进入 Finishing 后使用独立限时 Context 写入，成功和失败都会注销，重复 Finish 返回 ErrRunNotOpen。分别检查执行错误和 Finish 错误。业务失败的 RunOutcome 需要非空错误码和说明。

Record 和 Replay 的模型键必须非空，在 Run 内按分支和轮次稳定命名。直接工具使用独立的 ToolInvocationKey。声明工具用当前 Run 的成功 ModelCallRef 和原始声明，ID、名称、参数字节须相符，同一来源下每个声明只消费一次。Replay 失配不会消耗历史，Finish 成功也不证明所有历史都已消费。ToolResult.Error 是业务结果，Go error 表示执行失败。用 errors.Is 判断哨兵及底层原因，用 errors.As 读取 SDKError 的 Stage、RunID 和 CallID，避免输出可能包含凭据的 Cause。

流只允许一个 Recv 消费者，Close 须能打断阻塞读取。正常 EOF 后用 Result 取完整响应，提前退出仍须 Close，并单独检查清理错误。公开类型为 Chunk、ChunkDelta 和 ToolCallDelta。早期提案中的 ResponseAssembler 由 SDK 内部实现，外部无需自行组装。

## 存储与分析

| 包 | 推荐入口与兼容入口 | 数据与资源契约 |
| --- | --- | --- |
| agentscope、storage/memory | Recorder.Append、SnapshotReader.Snapshot、memory.New | 每个 Run 的 Sequence 连续。明确失败不推进，ErrCommitUnknown 使用相同 EventID 和 Sequence 确认一次，持续未知阻止后续写入。实现需支持并发和幂等 |
| storage/mysql、storage/mysql/migrations | MigrateUp、Open、New | 显式迁移，Open 持有连接池，New 借用池。先关闭 Scope，再关闭 Store，最后关闭借用池。保留 001–003，应用回退不得执行 003 down |
| storage/query、runquery | 查询 v1 Runs，旧 runquery 入口继续可用 | 数据库查询与 SDK 事件读取分开。v2 暂无 Runs 或 Export CLI |
| snapshotfile | v1 Loader、WriteReplaySnapshot、WriteDiagnosticExport，v2 WriteSDKSnapshot、LoadSDKSnapshot | 文件上限 16 MiB。诊断文件只供受限展示，不能作为可回放原件。导出前传入已知凭据，原件按敏感数据保存 |
| recording、replay | v1 Snapshot 和顺序 Replay | v2 使用 Scope 的 ModeReplay、SnapshotReader 和 ReplaySourceRunID，不能混用历史 |
| trace、agentscope | FromSnapshot、FromEvents、ReadEvents | 原始载荷未脱敏，只供授权代码使用。对外展示选用受保护报告 |
| analysis/inspect、analysis/diff、analysis/evaluate | v2 Describe、Align、CheckBudget。v1 Build、Compare、Evaluate 保留，原 inspect、diff、evaluate 导入继续可用 | v2 按稳定身份比较同版轨迹。仅支持模型次数、已开始工具次数和 Token 三类预算。证据不足返回 insufficient_evidence，已确定超限仍可判失败 |
| regression、agentscopetest | v1 Suite 及测试 Helper，跨来源预算使用 Trace Suite | 允许同一套件包含两版各自的预算案例，跨版本 Diff 不在支持范围 |

## 版本和变更策略

| 组件 | 本次验证组合 |
| --- | --- |
| 核心、integrations/eino、observability/otel | 同一候选提交，安装演练统一使用 v0.3.0-rc.1，非公开发布声明 |
| Go、Eino、OpenTelemetry Go | Go 1.27，Eino v0.9.24，OTel v1.44.0 |
| 快照与数据库 | v1 历史与诊断样本、SDK v2.0.0、MySQL 8.0。原始校验值见[兼容清单](../../testdata/compatibility.sha256) |

当前处于 v0 阶段，本轮保留旧导入、签名、错误身份和历史数据。后续变更若影响这些契约，应单独评审，在发布说明中提供替代入口与迁移步骤，再决定弃用窗口。internal、示例和实验不承诺公共 API 稳定性。正式版本及发布时间由维护者确定。
