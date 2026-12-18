# 工具接入

[工具实现](../../../examples/eino/internal/research/tools.go) 将原生 `search_language`、`calculate` 与 Registry 的 `search_ecosystem`、`compare_benchmark` 注册在同一节点。

```go
registered, err := integration.ToolsFromRegistry(registry)
if err != nil { return err }
node, err := integration.NewToolsNode(append(registered, native...), integration.ToolConfig{})
if err != nil { return err }
infos, err := node.ToolInfos()
if err != nil { return err }
bound, err := adapter.WithTools(infos)
if err != nil { return err }
```

将完整的模型回复传给 `node.Invoke(ctx, reply)`。Eino 并行调度同一回复中的工具，按声明顺序返回结果。将 Assistant Message 和所有工具回复依次加入下一轮历史。不要重编码 Arguments，SDK 会逐字节检查它与模型声明是否一致。

Middleware 从消息中取得 ModelCallRef，每个声明只调用一次 `Run.ExecuteTool`。工具实现只需执行业务逻辑。原生工具的字符串按字符串录制，Registry 的输出保留 JSON 类型。Registry 业务错误会返回含 `error.code` 和 `error.message` 的工具消息；执行异常、身份错误和录制失败通过 Go error 传播。并行分支出现错误时，已执行的同批工具可能已经产生副作用。
