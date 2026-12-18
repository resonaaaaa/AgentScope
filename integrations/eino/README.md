# AgentScope × Eino

Eino 负责 Graph 路由、对话历史和并行工具调度。AgentScope 通过 ChatModel 和 ToolsNode 适配器为每次模型及工具调用提供录制与离线回放。当前模块使用 Go 1.27 和 Eino v0.9.24。

## 先运行一个示例

在 `integrations/eino` 目录执行以下命令。首次构建需要下载 Go 依赖，四个示例均使用本地模型，无需密钥或数据库。

```sh
go run ./examples/basic
go run ./examples/streaming
go run ./examples/tools
go run ./examples/record-replay
```

[基础示例](examples/basic/main.go) 演示如何替换已有 Graph 的模型节点。[录制示例](examples/record-replay/main.go) 演示一次模型与工具调用的文件回放。[完整示例](../../examples/eino/main.go) 包含三轮模型和四次工具调用。要使用 DeepSeek、MySQL 或独立文件，请参阅[运行与回放](docs/record-replay.md)。

## 在其他 Go 项目中引用

当前仓库以本地模块联调。将下列路径改为实际检出路径，在使用方模块中执行。依赖模块自己的 `replace` 不会传递给使用方，因此需要同时指定两个模块。

```sh
go mod edit -replace github.com/resonaaaaa/AgentScope=../AgentScope
go mod edit -replace github.com/resonaaaaa/AgentScope/integrations/eino=../AgentScope/integrations/eino
go get github.com/resonaaaaa/AgentScope/integrations/eino@v0.0.0
```

`v0.0.0` 是本地占位版本。发布前应先确定核心 SDK 的可解析版本，再更新集成模块的依赖并发布子模块标签。

## 接入指南

- [已有 Graph 与新项目](docs/getting-started.md)
- [模型、流与调用键](docs/model-adapter.md)
- [工具绑定、调度与错误](docs/tool-integration.md)
- [Live、Record 和 Replay](docs/record-replay.md)
- [支持范围与限制](docs/limitations.md)
