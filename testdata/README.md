# 离线样本

以下命令从仓库根目录运行。示例将程序命名为 `agentscope-cli.exe`，避免与源码目录 `agentscope/` 同名。Linux 和 macOS 也可以直接运行这个文件。使用编译后的程序可取得原始退出码。

```sh
go build -o agentscope-cli.exe ./cmd/agentscope
./agentscope-cli.exe inspect snapshot testdata/snapshots/snapshot-v1.json
./agentscope-cli.exe diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json --json
./agentscope-cli.exe eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-pass.json
./agentscope-cli.exe eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-fail.json --json
./agentscope-cli.exe test --suite testdata/regression/suite.json --json
```

| 输入 | 预期行为 | 退出码 |
|---|---|---|
| [v1 快照](snapshots/snapshot-v1.json) | Inspect 输出轨迹 | 0 |
| [基线](diff/diff-baseline.json)与[候选](diff/diff-candidate.json) | Diff 成功生成报告，有差异也算比较成功 | 0 |
| [通过规则](evaluate/eval-rules-pass.json) | 基线通过全部规则 | 0 |
| [失败规则](evaluate/eval-rules-fail.json) | 用量证据不足，报告包含 `insufficient_evidence` | 1 |
| [回归套件](regression/suite.json) | 首个用例通过，候选的工具参数断言失败 | 1 |

Suite 中的 `../diff/diff-baseline.json` 和 `../diff/diff-candidate.json` 相对 Suite 所在目录解析。从其他工作目录调用时可传入 Suite 的绝对路径。另有独立的 [M2.4 库存回放样本](regression/replay-stock.json)，该 Suite 未引用它。

保留历史快照的原始字节和摘要。snapshots 目录固定了 v1 诊断和 v2 同步、交错、流失败与残缺文件。校验见 [SHA-256 清单](compatibility.sha256)，新旧混合回归见 [trace-suite](regression/trace-suite.json)。需要新 v2 样本时，按 [Eino 录制说明](../integrations/eino/docs/record-replay.md) 用本地模型生成临时快照。不要将含凭据或真实业务内容的文件提交到样本目录。
