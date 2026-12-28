# 验证 SDK、Runtime 与独立模块

使用 Go 1.27，在仓库根目录执行。离线验收会使用本地执行器和 TLS 测试服务。数据库和真实模型测试需单独启用。

```sh
go test -count=1 ./...
go test -race -count=1 ./agentscope ./storage/... ./snapshotfile ./trace ./analysis/... ./regression ./agentscopetest ./worker ./runtime/...
go test ./integrations/eino/... ./observability/otel/... ./examples/eino/... ./examples/otel/...
go vet ./... ./integrations/eino/... ./observability/otel/... ./examples/eino/... ./examples/otel/...
```

Linux 上运行 `bash testdata/consumer/check.sh`，逐一关闭工作区验证根模块、Eino、OTel、两组示例及独立实验模块，随后检查工作区和 CLI。请在干净的 Git 检出目录运行 `bash testdata/consumer/verify.sh`。该脚本使用 HEAD 创建候选模块，分别验证源码替换与独立安装，覆盖纯核心、Eino、OTel 和组合接入。

## 隔离 MySQL

使用空的 MySQL 8 测试库。将 AGENTSCOPE_MYSQL_TEST_DSN 与 AGENTSCOPE_RUNTIME_TEST_DSN 指向本次专用实例。测试会执行迁移、写入任务、启动进程和模拟租约过期。使用独立数据库，避免读写业务历史。

```sh
go test -v -count=1 -race ./storage/mysql ./cmd/agentscope ./examples/custom-agent
go test -v -count=1 -race -timeout 240s ./worker ./runtime/...
go test -v -count=1 ./examples/eino/... -run TestMySQLDemo
```

核对 TestQuery、TestMySQLPublic、TestMySQLCLI、TestMySQLSameHistory、TestWorkerProcesses 和 TestCheckpointMySQL 的 PASS 行。测试 DSN 缺失时这些检查会跳过。Worker 进程测试包含任务领取、租约失效、Checkpoint 恢复、终态重试、事件查询和使用空执行器重放。

## 验收场景

[架构与存储边界](architecture/README.md)说明执行与存储契约，[样本说明](../testdata/README.md)列出录制方法和预期结果，独立模块验证脚本位于 `testdata/consumer/`。测试只保证经 SDK 发起并被记录的调用可重放。Agent 自行访问网络、时间和文件系统等行为仍由调用者控制。
