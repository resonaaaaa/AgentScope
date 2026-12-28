# 为 AgentScope 接入 OpenTelemetry

应用已经使用 `Scope` 和 `Run` 时，只需在创建 Scope 时注入观察器。原生 Go 和 Eino 共用同一套生命周期。通过其他入口执行的 M1 顺序装饰器不在采集范围内。

## 运行示例

在仓库根目录执行以下命令。示例使用合成模型、本地工具、内存录制和内存导出器，不需要 API Key、数据库或 Collector。

```sh
go run ./examples/otel
```

原生 Go 和 Eino 各运行一次 Live、Record 和 Replay。前两次各执行一次模型和一次工具，Replay 读取同一进程内的录制。若回放期间调用了任一执行器，示例会报错。成功后输出两行 `replay executions = 0` 和本次实际采集到的指标名称与单位。

需要查看链路时，先启动支持 OTLP/HTTP 的 Collector，然后在 PowerShell 中设置目标并显式开启导出。

```powershell
$env:OTEL_EXPORTER_OTLP_ENDPOINT = "http://127.0.0.1:4318"
go run ./examples/otel -otlp
```

[示例应用](../../examples/otel/main.go) 使用服务名 `agentscope-example`，通过批处理器发送追踪，通过周期读取器发送指标。启用导出后，Replay 也会产生观测流量。生产环境应使用受信任的 HTTPS 地址，认证头由部署环境注入 `OTEL_EXPORTER_OTLP_HEADERS`，避免把凭据写入仓库。需要完全离线回放时保留默认设置。

## 在应用中装配

导入 `github.com/resonaaaaa/AgentScope/agentscope` 和 `github.com/resonaaaaa/AgentScope/observability/otel`，后者的包名为 `asotel`。两个模块在仓库中通过 `go.work` 关联。外部项目试用本地源码时需分别为两个模块配置本地 replace。

```go
func newScope(cfg agentscope.ScopeConfig, tp trace.TracerProvider, mp metric.MeterProvider) (*agentscope.Scope, error) {
    observer, err := asotel.New(asotel.Config{TracerProvider: tp, MeterProvider: mp})
    if err != nil {
        return nil, err
    }
    return agentscope.NewScopeWithObserver(cfg, observer)
}
```

这里的 `trace` 和 `metric` 分别来自 `go.opentelemetry.io/otel/trace` 和 `go.opentelemetry.io/otel/metric`。可以只传一个 Provider。两者都为 nil 时构造返回错误。需要关闭观测时直接调用 `agentscope.NewScope(cfg)`。

应用拥有 Provider、采样策略、Resource 和导出器。集成包不设置全局 Provider 或传播器。停机时先停止接收新请求，等待调用返回并结束 Run，再关闭 Scope，最后用独立限时 Context 刷新并关闭 Provider。观察回调同步执行，生产环境应使用有界批处理队列，避免在回调中等待网络或重新进入 Run。

## 查看链路

`agentscope.run` 继承 StartRun 收到的上游 Span。每次已登记的模型调用和工具执行各生成一个子 Span。工具通过 Link 指向声明它的模型。直接调用的工具没有来源 Link。Replay 使用本次运行的 RunID 和 CallID，历史 ID 只参与 SDK 内部匹配。

Eino 保留原有的 `ContextWithRun`、`ContextWithModelInvocationKey` 和消息引用传递方式。[示例代码](../../examples/otel/agents.go) 展示了模型适配器和 ToolsNode 如何复用同一个 Run。无需在 Provider 或中间件里重复创建这三种 Span。

HTTP 边界由应用显式传播。以下代码分别放在可信入站请求的处理器和访问可信下游的执行器中。调用 `StartRun` 时传入提取出的 `ctx`。出站请求使用执行器实际收到的 `callCtx`，才能将远端操作挂到本次模型或工具调用下。

```go
prop := propagation.TraceContext{}
ctx := prop.Extract(incoming.Context(), propagation.HeaderCarrier(incoming.Header))

// 在执行器内，对已确认的下游目标使用新请求头。
prop.Inject(callCtx, propagation.HeaderCarrier(outgoing.Header))
```

`propagation` 来自 `go.opentelemetry.io/otel/propagation`。只使用 W3C TraceContext，独立传递 traceparent 和 tracestate。不要整份复制入站请求头。可运行验证见 [TestUpstreamAndHTTP](observer_test.go)。

## 解释指标

| 指标 | 读取方式 |
| --- | --- |
| `agentscope.run.duration` | Run 登记至启动失败或最终提交，单位秒。业务状态看 outcome，最终提交结果看 Run Span 的 recording |
| `agentscope.call.duration` | 调用登记至收尾，包含录制与流消费者等待时间，单位秒。Histogram 的 count 即已结束调用数 |
| `agentscope.model.first_chunk.duration` | 到首次实际交付的延迟，单位秒。空块也计入，无块时缺省，不能用来衡量首 Token 延迟 |
| `agentscope.model.chunks` | 每个流结束时记录一次已交付块数，包括零块以及失败前交付的前缀 |
| `agentscope.model.tokens` | 仅统计 Live 和 Record 最终成功响应中的 prompt、completion。缺失时不估算 |
| `agentscope.recording.failures` | 按失败的逻辑写入及阶段计数。幂等确认成功及被前次失败拦截的后续提交不重复计数 |
| `agentscope.call.rejections` | 统计登记前的失配、重复、历史残缺、参数非法和 Run 已关闭。此时还没有调用 Span |

查询真实服务延迟时过滤 `agentscope.mode=replay`。关闭 Span 采样不影响指标。工具业务错误、主动关闭和取消保留 Unset，超时、执行异常、协议错误和录制失败标记 Error。关闭流时的清理错误独立标记，调用结果仍按原有 Close 和 Result 契约读取。

只有 Span 属性包含当前 RunID 和 CallID。模型名、工具名、调用键、声明 ID、原始错误、元数据和业务载荷均不作为观测字段。需要查看原始执行证据时，使用有权限的 Recording 读取路径。平台级指标口径见 [指标字典](../../docs/reference/metrics-dictionary.md)，模块验证命令见 [测试说明](../../docs/testing.md)。
