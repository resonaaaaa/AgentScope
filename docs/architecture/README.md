# M3.4 深化后的依赖边界

2026-12-19。这里说明当前实现，设计与施工顺序见[阶段指导](../design/M3设计草案.md#m34-construction)。本轮的工作树基线为 `4859d4c`。

```mermaid
flowchart TD
    CLI["cmd/agentscope"] --> Analysis["analysis/inspect、diff、evaluate"]
    Analysis --> T["trace"]
    Analysis --> Legacy["inspect、diff、evaluate 的 v1 入口"]
    Legacy --> T
    T --> R["recording"]
    T --> A["agentscope"]
    R --> A
    F["snapshotfile"] --> R
    F --> P["internal/protection"]
    Analysis --> P
    E["examples/eino"] --> I["integrations/eino"]
    I --> A
    E --> S["storage/mysql、memory"]
    S --> B["internal/storage/mysql 或 recording"]
    B --> A
```

箭头表示直接或经兼容入口的依赖方向。核心 SDK 不依赖分析、数据库、CLI 或 Eino。读取历史不会创建 Replay Session 消费者，也不会执行 Provider 或工具。

## 模块和命令

| 模块根目录 | 工作区 | 直接使用的本地模块 |
|---|---|---|
| 根目录 | 是 | 无 |
| integrations/eino | 是 | 根模块 |
| examples/eino | 是 | 根模块、integrations/eino |
| experiments/eino-spike | 否 | 无，独立验证 Eino 契约 |

商品示例从 cmd/demo 迁入 [examples/demo](../../examples/demo/)，共享商品逻辑继续放在 internal。完整研究示例从 cmd/eino-demo 迁入 [examples/eino](../../examples/eino/)，Graph 和故障测试随之迁入子模块的 internal/research。原两个命令路径已撤销。集成模块的四个基础示例使用自己的单工具模型，不能导入完整示例的私有代码。

## 接口边界

- [事件读取](../../agentscope/event_view.go)与 Replay 共用身份和顺序校验，保留原参数字节、空帧与缺失终点。ReadEvents 返回独立副本。事件视图和 [Trace](../../trace/) 包含未脱敏数据，禁止直接用于用户报告。
- [保护策略](../../internal/protection/)不依赖仓库其他包。snapshotfile 组装 v1 诊断元数据，继续验证两版文件完整性。脱敏、截断和调用方传入的凭据只影响展示，规则读原始证据。
- v1 的 Go 类型继续由原包定义，保留反射包路径、方法集和原错误身份。`analysis/inspect`、`analysis/diff`、`analysis/evaluate` 通过别名和函数转发支持旧接口，新的 Describe、Align、CheckBudget 直接使用 trace。错误变量按原值初始化，不能把跨包重新赋值当成同步配置。旧签名和 v1 CLI 输出由兼容测试约束。
- `storage/memory.New()` 创建独立 SDK 内存存储。`storage/mysql.New(db)` 借用连接池，`Open(ctx, dsn)` 创建并验证自有连接池。两者都应在活动 Run 结束后关闭 Store。重复关闭返回同一结果，借用池由调用方关闭。Scope 不接管注入资源。
- `storage/mysql.MigrateUp` 显式执行升级，构造 Store 不迁移数据库。SQL 与嵌入声明位于 [storage/mysql/migrations](../../storage/mysql/migrations/)，原 migrations.Files 仍可用。应用回退不得运行 003 down。storage/query 保留 runquery 的类型身份，列表只覆盖 v1。

## 验收和发布

参见[测试指南](../testing.md)、[外部消费用例](../../testdata/consumer/consumer_test.go)和[命令指南](../guides/README.md)。工作区、仓库外本地替换和发布版消费是三项独立验证。发布前须在仓库外关闭工作区，创建全新 go.mod，不添加 replace，分别解析核心和 Eino 子模块版本，再复制消费用例执行测试。当前未验证公开发布版。
