# SDK 集成验收

`go test -count=1 ./test/integration` 使用本地实现验证模型、工具、并行交错、流式中断、快照和离线重放。数据库联测和工作区命令见[测试说明](../../docs/testing.md)。

TestLiveDeepSeekRecordReplay 仅在显式设置 AGENTSCOPE_LIVE_E2E=1 时运行。需配置 DEEPSEEK_API_KEY 和专用 AGENTSCOPE_MYSQL_TEST_DSN，可选 DEEPSEEK_MODEL 和 DEEPSEEK_BASE_URL。该用例会发送一次真实同步请求并产生费用，随后从 MySQL 重放并核对总调用次数。
