# 运行与回放

在仓库根目录使用本地 Go 工作区，或进入 `examples/eino` 将命令中的 `go run ./examples/eino` 改为 `go run .`。

```sh
go run ./examples/eino -mode live
go run ./examples/eino -mode record -file research.json
go run ./examples/eino -mode replay -source <录制时的RunID> -file research.json
```

在仓库根目录运行 `go run ./cmd/agentscope inspect snapshot research.json --json` 可检查已录制的流帧和工具来源，无需启动 Agent。Record 会打印回放参数。请选择新文件，已有文件不会被覆盖。默认使用固定的 Mock 和内存 Recorder，吞吐量数字是演示数据。Mock 的问题与回答逻辑仅适用于示例场景。

| 检查项 | Live | Record | Replay |
|---|---|---|---|
| Graph 与 RunOutcome | 执行并提交 | 执行并提交 | 执行并提交 |
| 模型与工具 | 调用底层实现 | 调用底层实现 | 仅读取历史 |
| 模型、Chunk、工具事件 | 不持久化 | 内存或 MySQL，结束后导出文件 | 由 SDK 快照提供 |
| 网络 | 取决于 Provider | 取决于 Provider 和存储 | 构建完成后无需网络 |

## 使用真实 Provider 与 MySQL

在进程环境或运行目录的 `.env` 中配置 `DEEPSEEK_API_KEY`，可选 `DEEPSEEK_BASE_URL`。MySQL 模式还需 `AGENTSCOPE_MYSQL_DSN`，数据库应已在空库应用 Recording 的 001_sdk 基线。命令本身不会自动迁移。真实请求会消耗模型额度。

```sh
go run ./examples/eino -mode live -model deepseek-flash
go run ./examples/eino -mode record -model deepseek-flash -store mysql -file deepseek.json
go run ./examples/eino -mode replay -model deepseek-flash -source <录制时的RunID> -file deepseek.json
```

回放时保留原 `-model`、`-question` 和工具定义。程序只加载 SDK 文件并以 nil Provider 构造模型。它不读取密钥或连接 MySQL。SDK 按键和来源验证每次调用且禁止重复消费，示例在成功结束前再核对两类调用总数。若出现 `ErrIncompleteReplay`，检查 Graph 是否提前结束或快照中是否还有其他调用。

快照包含问题、模型输出和工具数据，按业务数据管理。默认 CI 不使用真实模型密钥。
