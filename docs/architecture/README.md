# 执行和证据的边界

```mermaid
flowchart TD
  A["Agent / Eino / Worker"] --> R["Scope → Run"]
  R --> C["ModelCall / StreamModelCall / ExecuteTool / ExecuteToolDirect"]
  C --> E["ExecutionEvent"]
  E --> S["memory / mysql"]
  S --> H["已校验的历史"]
  F["原始快照"] --> H
  H --> I["Replay 调用身份索引"]
  H --> T["trace.FromEvents"]
  T --> V["Inspect / Diff / Evaluate / Regression"]
```

## 一次调用

Run 同时登记调用身份和活动名额。开始事件提交成功后才访问执行器。收尾写入使用独立限时 Context，失败时也会释放活动名额。Run.Finish 拒绝仍有活动操作的请求，提交终态后从 Scope 注销。Scope 锁、Run 生命周期锁和每个 Run 的事件提交锁独立，执行器不占用提交锁。

提交锁内分配连续序号。遇到不确定结果，使用同一事件 ID 和序号确认。仍无法确认时，阻止该 Run 继续写入。明确失败不推进序号。历史中缺失 Run 终点或调用终点时，Trace 会标出缺口。

## 身份与顺序

模型用调用键，主动工具用工具键，模型声明的工具用来源调用与声明 ID。SDK 核对工具名和原始参数字节。重放时当前引用映射回历史调用。严格模式按开始事件顺序消费，完成顺序独立。分析层只读取投影，没有权限推进重放状态。

## 存储与部署

Recording 迁移使用 recording_schema_migrations，首版脚本为 [001_sdk](../../storage/mysql/migrations/001_sdk.up.sql)。sdk_runs 与 sdk_events 同事务更新。开始和结束时间以 Unix 纳秒保存。运行摘要包含 Agent 类型、版本、状态和完整性。查询按开始时间与 RunID 倒序分页。

在专用空库调用 storage/mysql.MigrateUp。Runtime 仍使用 runtime_schema_migrations 和原迁移链。切换时先停旧 Worker 和 Runtime，确认两个 DSN 与快照目录。共库部署在同一空库执行两套迁移，分库部署同时建立配套的 Runtime 库。冒烟测试覆盖任务提交、结果查询、录制和离线重放。回退时切回对应代码与配套库。禁止混用指向不同录制历史的 Attempt。

Go 工作区含根模块、integrations/eino、observability/otel、examples/eino 和 examples/otel。实验模块 experiments/eino-spike 单独构建。核心 agentscope 包不依赖框架、数据库或遥测实现。
