# AgentScope 文档索引

[M4.4 Runtime 与 Worker](../runtime/README.md) · 支持 Agent 执行、SDK 记录、持久化快照和跨进程恢复。

[现行架构](architecture/README.md) · [命令指南](guides/README.md) · [实现参考](reference/README.md)

[原生 Go 快速开始](../examples/custom-agent/) · [公共 API](reference/public-api.md) · [M3 验收与发布说明](acceptance/M3验收报告.md)

## 按使用场景选择入口

| 任务 | 入口与运行条件 |
|---|---|
| 为原生 Go 或 Eino Agent 接入 OpenTelemetry | 在仓库根目录执行 `go run ./examples/otel`。默认离线运行，见[观测接入与 OTLP 导出](../observability/otel/README.md) |
| 在本地体验流式模型、并行工具与离线回放 | 在仓库根目录执行 `go run ./examples/eino -mode live`。默认使用本地模型。见[三模式运行说明](../integrations/eino/docs/record-replay.md) |
| 给已有 Eino Graph 接入 SDK | [最小接入](../integrations/eino/docs/getting-started.md) · [模型与调用键](../integrations/eino/docs/model-adapter.md) · [工具与来源](../integrations/eino/docs/tool-integration.md) · [限制](../integrations/eino/docs/limitations.md) |
| 调试商品 Agent 的顺序录制与回放 | [商品 Demo](../examples/demo/main.go) 的 Live 和 Record 调用 DeepSeek，Record 和 Replay 需要 MySQL。参数与配置见[根目录说明](../README.md)第 5–8 节 |
| 检查、比较或评估已有记录 | [命令行工具](../cmd/agentscope/) 显式选择 run、snapshot、sdk-run 或 sdk-snapshot。[离线样本](../testdata/README.md)可直接用于验证 |
| 运行测试或复核框架升级风险 | [测试说明与 CI](testing.md) · [Eino 独立实验](../experiments/eino-spike/README.md) |

## 先确认记录格式

商品 Demo 通过 `recording` 装饰器保存调用，`replay.Session` 按顺序消费。分析命令使用 `recording.Snapshot`。v1 诊断导出可能经过脱敏和截断，只供检查。

SDK 的 Scope、Run 和 Eino 示例使用 v2 事件。回放通过稳定调用键和工具声明来源匹配。Eino Demo 导出的文件应交给同一 Demo 的 Replay 或 `snapshotfile.LoadSDKSnapshot`，不能直接用于上述 v1 分析命令。两种格式都有完整性校验，不能通过修改版本号转换。

## 存储与快照

公共 SDK 存储提供 [MySQL](../storage/mysql/) 和 [Memory](../storage/memory/) 两种入口。同一个 Recorder 的 v1 接口和 `.SDK()` 视图分别读取各自的记录。[内存实现](../recording/sdk_memory.go)共享实例锁。[MySQL 实现](../internal/storage/mysql/sdk_store.go)保留在 internal，v1 查询使用 runs 表，SDK 使用独立的 sdk_runs 和 sdk_events 表。已有库按顺序应用[迁移](../storage/mysql/migrations/)，001 建立 v1 表，002 增加查询索引，003 增加 SDK 表。升级前先备份，回退 003 会删除 SDK 数据。

[v1 文件](../snapshotfile/v1_file.go)和 [v2 文件](../snapshotfile/v2_sdk.go)共用[文件外层结构和摘要算法](../snapshotfile/envelope.go)，各自校验内容。摘要覆盖格式、版本和原始 Payload 字节，重新排版 Payload 也会影响校验。

## 阅读顺序

架构调整请从 [M3.4 分阶段施工指导](design/M3设计草案.md#m34-construction) 查看 R1～R10 的依赖、验收与回退条件。

[M3.4 架构重构方案](design/M3设计草案.md#m34-initial)说明各阶段的调整范围。[统一 Trace 演进设计](design/M3设计草案.md#m34-trace)记录方案，已开放的 SDK 检查、对齐和预算接口见命令指南。

[产品定位](产品定位.md)说明场景与目标。[核心类型参考](design/core-types.md)按十四层说明实现。设计草案保留历史方案，核对公开签名时以对应包源码为准。

| 阶段 | 目标 | 设计与实现说明 |
|---|---|---|
| M1 | [录制与离线重放](milestones/里程碑一-核心录制与离线重放.md) | [架构指导](design/M1架构指导.md) · [设计草案](design/M1设计草案.md) |
| M2 | [检查、比较与评估](milestones/里程碑二-轨迹检查对比与回归评估.md) | [设计草案](design/M2设计草案.md) · [Go 测试辅助](../agentscopetest/) |
| M3 | [通用 Go SDK](<milestones/里程碑三-通用 Go Agent 基础设施 SD.md>) | [架构指导](design/M3设计草案.md#m3-architecture) · [设计草案](design/M3设计草案.md) · [Eino 集成](../integrations/eino/README.md) |
