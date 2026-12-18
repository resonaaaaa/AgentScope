# 模型与流

`NewChatModel(provider, Config{Model: name})` 返回可用作 Eino ChatModel 的适配器。调用 `WithTools` 会得到新实例，原实例的绑定保持不变。带工具的真实模型需要实现 Eino 的 `ToolCallingChatModel`。Replay 可以传入 nil Provider，仍需绑定与录制时一致的工具和模型名。

## 调用键

```go
ctx = integration.ContextWithRun(ctx, run)
key := as.ModelInvocationKey(fmt.Sprintf("planner/step-%d", step))
ctx = integration.ContextWithModelInvocationKey(ctx, key)
reader, err := bound.Stream(ctx, messages)
if err != nil { return err }
defer reader.Close()
reply, err := schema.ConcatMessageStream(reader)
if err != nil { return err }
```

键标识逻辑调用。相同请求可能出现多次，并行分支应加入分支名，循环应加入轮次。不要使用时间戳或实际完成顺序。Context 中没有键时才会使用 `Config.InvocationKeyResolver`，两者都没有时返回 `ErrMissingInvocationKey`。

## 同步与流式消费

`Generate(ctx, messages)` 返回完整 Assistant Message。流式调用应读至 EOF，最后的元数据帧携带本次 Run 的来源引用。只截取首帧或工具参数增量会丢失引用。需要边读边显示时，可参考 [planner](../../../examples/eino/internal/research/graph.go) 将已读帧交给 `schema.ConcatMessages`。提前停止时关闭 reader，取消时等待 SDK 完成收尾。

可用 `go run ./examples/streaming` 观察增量及来源标记。遇到读取、协议或记录错误应终止当前轮，保留已显示的文本用于诊断。
