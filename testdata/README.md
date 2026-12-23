# 可复现的 SDK 样本

在仓库根目录运行 `go run ./testdata/generate`。生成器使用真实 SDK、内存 Store 和本地模型与工具，在导出前固定 RunID、事件 ID、调用引用和时间。输出会覆盖下列快照和差异样本。规则与套件是手写的验收输入。运行 `sha256sum -c testdata/fixtures.sha256` 核对当前基线。

| 文件 | 验收目的 |
| --- | --- |
| snapshots/sync.json | 同步声明工具和主动工具各一次。最终业务输出含 stock，确认 30 Token |
| snapshots/interleaved.json | 两条流各四帧，交错四次工具调用。第二条流先完成 |
| snapshots/failed.json | 三帧后接收失败，保存前缀和失败分类 |
| snapshots/partial.json | 截取运行前五个事件，缺少调用和 Run 终点。上限未超时仍缺证据 |
| snapshots/diagnostic.json | 从 sync 导出的结构摘要。只允许 inspect |
| diff/diff-baseline.json、diff/diff-candidate.json | lookup 参数 id 从 1 变成 2，业务输出 stock 从 42 变成 41。缺少最终 Usage |
| evaluate/eval-rules-pass.json | 在差异基线上通过 |
| evaluate/eval-rules-fail.json | 基线调用了禁止工具，Token 预算证据不足 |
| evaluate/sdk-budget.json | sync 在三项上限内 |
| regression/suite.json | 依次通过、违规、证据不足。退出码为 1 |

[CLI 使用示例](../docs/guides/) · [独立模块验收](../docs/testing.md)
