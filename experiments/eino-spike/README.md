# Eino v0.9.24 预研归档

这组实验直接调用 Eino，用于框架升级前后复核底层行为。实际接入请使用 [Eino 集成模块](../../integrations/eino/README.md)。实验有独立的 go.mod，不在根工作区内。进入 `experiments/eino-spike` 后运行以下命令。

```sh
GOWORK=off go test -v -count=1 ./...
```

PowerShell 先设置 `$env:GOWORK = "off"`，再运行 `go test -v -count=1 ./...`。建议使用独立终端，避免影响后续工作区命令。

| [实验](spike_test.go) | 复核内容 |
|---|---|
| TestChatModel | 模型绑定隔离、Generate、Stream 与 EOF |
| TestStreamLifecycle | 读端提前关闭、写端退出和阻塞读取的解除 |
| TestStreamMetadata | 消息合并及复制后的来源元数据 |
| TestGraphTools | Graph 并行调度时的上下文、调用 ID 和原始参数 |
| TestToolResultEncoding | 原生字符串编码、业务结果、执行异常及中间件替换 |

升级前记录原版本的测试输出，升级候选版本后逐项比较，尤其留意仅写入日志的错误链观察。再运行[完整 Graph 验收](../../integrations/eino/acceptance_test.go)及集成模块的竞态检测。实验通过只表明对应 Eino 行为符合断言。
