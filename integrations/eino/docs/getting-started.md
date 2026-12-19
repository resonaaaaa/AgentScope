# 接入 Eino Graph

## 已有 Agent

保留原 Graph 的边和分支，在注册节点前包装原模型和工具。下面的片段假设 `provider` 实现了 Eino 的 `model.ToolCallingChatModel`，`tools` 是原有的 `[]tool.BaseTool`，`integration` 指向本模块。

```go
node, err := integration.NewToolsNode(tools, integration.ToolConfig{})
if err != nil { return err }
infos, err := node.ToolInfos()
if err != nil { return err }
adapter, err := integration.NewChatModel(provider, integration.Config{Model: "planner"})
if err != nil { return err }
bound, err := adapter.WithTools(infos)
if err != nil { return err }
if err = g.AddChatModelNode("model", bound); err != nil { return err }
return g.AddLambdaNode("tools", compose.InvokableLambdaWithOption(node.Invoke))
```

工具节点接收 `*schema.Message`，返回 `[]*schema.Message`。原生 `AddToolsNode` 要求具体类型，所以这里通过 Lambda 注册适配器。调用 Graph 前使用 `ContextWithRun` 注入当前 Run。单轮 Graph 可以同时注入固定的 `ContextWithModelInvocationKey`，循环 Graph 则应在每一轮模型调用前单独设置键。

[最小可运行程序](../examples/basic/main.go) 展示了同步模型节点、编译、Run 创建及失败收尾。示例只打印模型产生的工具声明。

## 从零搭建多轮 Agent

[Research Graph](../../../examples/eino/internal/research/graph.go) 将历史消息保存在单次调用的会话中。planner 读取模型流，合并完整消息。有工具声明时 Graph 转入 tools 节点，将回复追加到历史，再进入 planner。模型返回正文且没有工具声明时 Graph 结束。每次运行最多执行 11 个节点。

[装配入口](../../../examples/eino/main.go) 用同一组工具分别创建带模型的录制实例和无模型的回放实例。`Agent.Run` 每次创建独立 Scope 和 Run，按成功、失败或取消提交结果，再关闭 Scope。外部数据库连接由创建方关闭。
