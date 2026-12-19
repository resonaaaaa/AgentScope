# 本地运行和分析

命令从仓库根目录执行。Go 1.27 工作区包含根模块、Eino 集成和完整研究示例。商品示例的真实模型配置见[根说明](../../README.md)，独立研究示例默认使用本地 Mock。

```sh
go run ./examples/eino -mode live
go run ./examples/eino -mode record -file research.json
go run ./cmd/agentscope inspect sdk-snapshot research.json --json
go run ./cmd/agentscope diff sdk-snapshot research.json sdk-snapshot research.json --json
go run ./cmd/agentscope eval sdk-snapshot testdata/snapshots/v2-sync.json --rules testdata/evaluate/sdk-budget.json
go run ./cmd/agentscope test --trace-suite testdata/regression/trace-suite.json --json
```

录制需要新文件。离线重放使用录制输出中的 RunID，详见 [Eino 说明](../../integrations/eino/docs/record-replay.md)。要查看进程退出码，请先编译 CLI，再执行相同参数。最后一条混合套件预期依次得到 passed、failed、insufficient_evidence，CLI 返回 1。

| 来源 | 文件 | 数据库 |
|---|---|---|
| v1 | snapshot | run |
| SDK v2 | sdk-snapshot | sdk-run |

两版可能有同一个 RunID，不自动跨表或跨格式重试。纯文件分析无需数据库。v1 诊断文件只支持受保护检查。列表和导出沿用 v1。SDK Inspect 保留帧序号、失败前缀、来源位置和缺口，不打印原始参数。Diff 接受两份同版来源，SDK 输出使用开始序号定位，候选和歧义不能作为回放键。

SDK 的 --rules 接受非负整数上限 max_models、max_tools、max_tokens，至少提供一项。模型和工具按实际开始次数计数。只有完整响应的 Usage 进入确认总量，失败流中的用量单列。下界已超限时判失败，未超限但所需证据缺失时判证据不足。v1 的规则文件和 --suite 保持原协议。

--trace-suite 使用独立的 [trace-budget/1 样例](../../testdata/regression/trace-suite.json)。每项包含 kind、reference 和 budget，文件相对套件目录解析。结果按声明顺序返回。通过为 0，失败或证据不足为 1，参数或配置错误为 2，读取或运行错误为 3。