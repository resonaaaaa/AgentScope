# 本地运行和分析

先在仓库根目录执行 `go build -o agentscope-cli ./cmd/agentscope`。文件分析可离线运行。查询数据库时配置 AGENTSCOPE_MYSQL_DSN。

```sh
./agentscope-cli runs --agent-type demo-agent --status succeeded --limit 10 --json
./agentscope-cli inspect run RUN_ID --json
./agentscope-cli export run RUN_ID --format replay --out run.json
./agentscope-cli export snapshot run.json --format diagnostic --out report.json
./agentscope-cli inspect snapshot report.json
./agentscope-cli diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json
./agentscope-cli eval snapshot testdata/snapshots/sync.json --rules testdata/evaluate/sdk-budget.json
./agentscope-cli test --suite testdata/regression/suite.json --json
```

来源统一写成 run ID 或 snapshot PATH。续页时将 next_cursor 传给 --cursor 并保留原来的筛选条件。诊断文件仅能检查。原始文件可能包含业务机密，凭据扫描不能代替访问控制。

规则文件支持 [版本化规则](../../testdata/evaluate/eval-rules-pass.json) 和 [预算简写](../../testdata/evaluate/sdk-budget.json)。运行规则为 run.status、run.error_kind、run.error_code。输出规则为 output.contains、output.regex、output.json，读取 Agent 交付的结果。工具规则为 tool.required、tool.forbidden、tool.count、tool.arguments，按实际开始事件计数。JSON 路径采用 JSON Pointer。

预算规则为 budget.model_calls、budget.tools、budget.total_tokens，分别对应 max_models、max_tools、max_tokens。上限 100 时，已确认 101 后中断仍属违规。确认 90 后只观察到帧内 20 时证据不足。确认值不重复累计尾帧。

[套件](../../testdata/regression/suite.json)中的相对路径以套件文件所在目录为准。退出码 0 表示成功，1 表示断言失败或证据不足，2 表示参数或配置错误，3 表示读取或运行错误。Diff 发现差异仍返回 0，请读取 Changes。
