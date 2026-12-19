# 把现有循环接入 Run

在仓库根目录使用 Go 1.27 运行。示例使用本地合成数据，无需 API Key、数据库、框架或 Collector。输出文件使用排他创建，复跑时请换用新文件名。

```sh
go run ./examples/custom-agent -lifecycle
go run ./examples/custom-agent -record baseline.json
go run ./examples/custom-agent -registry -reverse -record candidate.json
go run ./examples/custom-agent -replay baseline.json -reverse
go run ./cmd/agentscope inspect sdk-snapshot baseline.json --json
go run ./cmd/agentscope diff sdk-snapshot baseline.json sdk-snapshot candidate.json --json
```

首次运行只记录 Run 的起止，得到 2 个事件。第二次接入 [main.go](main.go) 中的 StreamingModel、ModelExecutor 和自定义 ToolExecutor。第一轮按索引交错输出两个平方计算的参数。等流正常结束并取得 Result 后，并发执行两个声明。第二轮按声明顺序接收结果，返回 `1,4`。共 13 个事件，实际执行两次模型、两次工具。

第三次改用 Scope 持有的 ToolRegistry，并让右侧工具先结束。两条路径各在自己的 Run 中执行声明。第四次在新进程读取第一份文件，按不同顺序回放，输出 `answer=1,4 frames=3 model_exec=0 tool_exec=0`。另用 `-split` 只改变分片，或用 `-changed` 把左侧参数改为 3，后者回放也传 `-changed`，期望回答为 `9,4`。

将 `main.go` 复制到仓库外的空目录，按下面的方式消费本地源码。将路径换为实际检出位置。

```sh
export GOWORK=off
go mod init example.org/agent
go mod edit -replace github.com/resonaaaaa/AgentScope=/absolute/path/to/AgentScope
go mod tidy
go run . -record first.json
go run . -replay first.json
```

示例里的完成顺序屏障用于复现实验。生产环境按业务调度并发，流实现应让 Close 能打断阻塞读取。原始文件包含请求和响应，按敏感证据管理。可选扩展见 [Eino](../../integrations/eino/README.md)、[OTel](../../observability/otel/README.md) 与 [MySQL 所有权及兼容范围](../../docs/reference/public-api.md)。
