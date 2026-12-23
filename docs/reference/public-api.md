# SDK 公共 API 与资源所有权

新项目从 [两轮 Agent](../../examples/custom-agent/) 开始。包路径均相对 `github.com/resonaaaaa/AgentScope`。在检出目录运行 `go doc ./agentscope.Run` 和 `go doc ./agentscope.Scope` 查看完整签名。[外部消费用例](../../testdata/consumer/) 负责验证导入、录制和离线重放。

## 执行与扩展

| 包 | 推荐入口 | 边界 |
| --- | --- | --- |
| agentscope | NewScope、Scope.StartRun、Run.Finish、Scope.Close | Scope 可并发共享，创建时冻结 ToolRegistry 副本。活动 Run 阻止 Close，Close 可重复，注入的 Recorder、Reader 和 Observer 均由调用者管理 |
| agentscope | Run.ModelCall、StreamModelCall、ExecuteTool、ExecuteToolDirect | 用 ModelExecutor、StreamingModel、ToolExecutor 接入自有实现。ToolRegistry 实现 ToolExecutor |
| provider/deepseek | NewClient、NewAdapter | Adapter 支持同步和流式执行。调用者管理 HTTP 客户端，使用 HTTPS，密钥从进程配置注入。非流式响应上限 8 MiB |
| integrations/eino | ContextWithRun、ContextWithModelInvocationKey、NewChatModel、NewToolsNode | 可选模块。流合并须保留模型引用，工具节点使用同步 InvokableTool。见[限制](../../integrations/eino/docs/limitations.md) |
| observability/otel | asotel.New、agentscope.NewScopeWithObserver | 可选模块。应用负责入站提取、出站传播、采样和导出。先等调用与 Run 结束，关闭 Scope 后再限时刷新并关闭 Provider。见[指南](../../observability/otel/README.md) |

每个 Run 只允许一个 Finish 获得收尾权。活动操作或非法 Outcome 会拒绝本次 Finish，可以修正后重试。进入 Finishing 后使用独立限时 Context 写入，成功和失败都会注销，重复 Finish 返回 ErrRunNotOpen。分别检查执行错误和 Finish 错误。业务失败的 RunOutcome 需要非空错误码和说明。

Record 和 Replay 的模型键必须非空，在 Run 内按分支和轮次稳定命名。直接工具使用独立的 ToolInvocationKey。声明工具用当前 Run 的成功 ModelCallRef 和原始声明，ID、名称、参数字节须相符，同一来源下每个声明只消费一次。默认 Replay 允许并行调用重排。StrictReplay 另外校验业务输入、配置、开始顺序、输出、错误及历史耗尽。错参后可用正确请求重试，FirstDivergence 保留首个偏离，严格 Finish 仍报告偏离。ToolResult.Error 是业务结果，Go error 表示执行失败。用 errors.Is 判断哨兵及底层原因，用 errors.As 读取 SDKError 的 Stage、RunID 和 CallID，避免输出可能包含凭据的 Cause。

流只允许一个 Recv 消费者，Close 须能打断阻塞读取。正常 EOF 后用 Result 取完整响应，提前退出仍须 Close，并单独检查清理错误。公开类型为 Chunk、ChunkDelta 和 ToolCallDelta。早期提案中的 ResponseAssembler 由 SDK 内部实现，外部无需自行组装。

## 存储与分析

| 包 | 入口 | 调用约定 |
| --- | --- | --- |
| storage/memory | New | 并发安全，Snapshot 返回独立副本 |
| storage/mysql | MigrateUp、Open、New、ListRuns | 显式迁移。Open 持有池，New 借用池。先关 Scope，再关 Store，最后关闭借用池 |
| storage/query | Filter、Cursor、Page | From 包含下界，Until 排除上界。续页保持原筛选条件 |
| snapshotfile | WriteSDKSnapshot、LoadSDKSnapshot | 原始文件可作为 SnapshotReader。只读诊断使用 WriteDiagnostic、ReadDiagnostic |
| agentscope、trace | ReadEvents、FromEvents | 包含未脱敏证据，供可信代码使用 |
| analysis/inspect、analysis/diff | Describe、Compare、Align | 受限时间线、差异位置、稳定身份对齐和候选歧义 |
| analysis/evaluate | Compile、ParseConfig、Evaluate、CheckBudget | 校验规则、执行断言、区分违规与证据不足 |
| regression、agentscopetest | ParseSuite、EvaluateCase、RecordCase、ReplayCase、RequirePass | 历史评估、现场录制和严格重放共用 CaseResult |

[核心类型](core-types.md) · [迁移边界](../architecture/) · [规则与命令](../guides/)
