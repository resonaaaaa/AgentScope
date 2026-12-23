# 核心类型与调用链

## 执行

ScopeConfig 选择 Live、Record 或 Replay。Scope.StartRun 冻结 RunOptions 中的业务证据和元数据。Run.ID 标识本次执行，ReplaySourceRunID 指向另一条历史。RunOutcome 由 Agent 在完成所有模型、工具和流操作后提交。

| 证据 | 含义 |
| --- | --- |
| AgentType、AgentVersion | 标识逻辑 Agent 及其版本 |
| Input、Config | 输入使用 Evidence，配置使用 JSON。显式空对象可写为 {} |
| Output | 实际交付结果。文本用 TextEvidence，聊天消息用 MessageEvidence，Worker 结果用 JSONEvidence |
| RunError | Kind 表示分类，Code 和 Message 表示业务错误。SDKError 另行描述执行与录制边界 |

nil Evidence 表示未提供。JSONEvidence 可显式表示 null、零和 false。严格重放要求记录包含 Agent 身份、输入、配置和完整终点，成功时还需业务输出。缺失证据会返回 ErrInsufficientEvidence。默认重放仅按调用身份与请求匹配。

## 模型和工具

ModelExecutor.Call 处理同步请求。StreamingModel.GenerateStream 返回单消费者流，Run 在 Recv 过程中记录 Chunk 并校验增量。结束原因之后只允许独立 Usage、空帧和 EOF。正常 EOF 后通过 Result 取完整响应。中断时保留已观察的帧和失败阶段。

Run.ModelCall 与 Run.StreamModelCall 均产生 ModelCallRef。模型声明的工具在成功后用 ExecuteTool 执行。主动调用走 ExecuteToolDirect。工具接收自有参数副本，ToolResult.Output 与业务 Error 互斥。调用失败通过 Go error 返回。

## 只读分析

ExecutionEvent 按 RunID、Sequence 确定位置，EventID 用于幂等确认。ReadEvents 校验完整历史结构并解码为 EventView。trace.FromEvents 按开始顺序生成 Step，保留终点、声明位置、帧和失败。Trace.Usage 将最终响应确认值与流内观察值分开。Diff 的候选匹配不参与 Replay。

快照版本 3.0.0 只接收当前编码。诊断导出只保留结构摘要。存储摘要、事件和 Runtime 资源的关系见[架构说明](../architecture/)。
