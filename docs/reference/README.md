# 实现参考

[公共 API、资源所有权与版本范围](public-api.md)

[核心类型与实现参考](../design/core-types.md)保留原文件路径、十四层顺序及章节锚点。[事件访问约定](../design/M3设计草案.md#m34-event-view)与 [Trace 设计](../design/M3设计草案.md#m34-trace)记录设计依据。现行模块边界见[架构说明](../architecture/README.md)。

- [事件视图](../../agentscope/event_view.go)与[调用投影](../../trace/projection.go)
- [预算证据](../../trace/usage.go)与[混合来源套件](../../regression/trace_budget.go)
- [样本和迁移校验清单](../../testdata/compatibility.sha256)
