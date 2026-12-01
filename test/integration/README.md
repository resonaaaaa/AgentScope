# Phase 4 集成测试

为测试准备一个独立的 MySQL 8.0 schema，账户需能执行迁移并读写测试表。测试只读取 AGENTSCOPE_MYSQL_TEST_DSN 连接测试库，自动应用嵌入迁移，并在结束时按 Run ID 清理本次数据。库与表可供下一次运行复用。

PowerShell 中可单独运行离线重放验收。

```powershell
$env:AGENTSCOPE_MYSQL_TEST_DSN = 'test_user:test_password@tcp(127.0.0.1:3306)/agentscope_integration'
go test -v -count=1 ./test/integration -run '^TestMySQLRecordReplay$'
```

测试用本地 TLS 服务录制商品和库存查询。关闭模型服务及写入连接池后，由新连接池读取并重放。测试检查结果、完整事件消费、结束时的调用计数，以及偏离和损坏记录的诊断。Tripwire 的拦截范围是注入的 HTTP Transport 和已注册的工具 Executor。

本地缺少测试 DSN 时会跳过该测试。CI 的 MySQL Job 提供专用服务和 DSN，并检查集成测试实际通过。另有 MySQL 存储层测试需要空 schema，运行整仓单元测试时可省略测试 DSN。

真实 DeepSeek E2E 默认跳过。需要验证真实录制时，在同一个测试环境中提供 DEEPSEEK_API_KEY，并显式开启以下测试。可以通过 DEEPSEEK_MODEL 和 DEEPSEEK_BASE_URL 选择模型和端点。

```powershell
$env:AGENTSCOPE_LIVE_E2E = '1'
go test -v -count=1 ./test/integration -run '^TestLiveDeepSeekRecordReplay$'
```

若 MySQL 无法连接，检查测试 DSN 指向的 schema 和账户权限。若录制因模型返回的调用顺序或响应不一致而失败，可先检查本地模型桩用例是否通过，再检查真实模型的回答。
