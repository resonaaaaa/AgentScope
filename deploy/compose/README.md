# AgentScope Docker Compose 演示环境（M5.5）

本目录提供可重复部署的本地完整演示栈，明确分为 **基础演示（Echo，零外部模型依赖）** 与 **完整演示（Echo + Research Agent 真实模型 Provider，双 Worker 均支持接管）** 两种模式，并支持纯业务核心与全量可观测性（OTel Collector + Prometheus + Tempo + Grafana）组合。

## 1. 生成本地凭证（动态 MySQL 账号密码 + 非重叠 API 令牌）

在 `deploy/compose` 目录下执行初始化脚本，自动生成随机 MySQL 密码（`01-init.sh` 在容器首次初始化时按环境变量动态创建最小权限账号，无硬编码密码）与非重叠令牌，写入不入库的 `deploy/compose/.env`：

```powershell
.\smoke\init-env.ps1
```

如需运行**完整演示模式（Research Agent）**，请在 `deploy/compose/.env` 中填入真实模型密钥 `DEEPSEEK_API_KEY`（该密钥仅注入 Worker A/B 容器，绝不传给 Runtime 或 Console）。

校验编排配置（请勿将展开后的明文凭证粘贴进工单或验收报告）：

```powershell
docker compose --profile observability config --quiet
docker compose -f compose.yaml -f compose.full-demo.yaml --profile observability config --quiet
```

## 2. 启动组合

### 模式 A：纯业务核心（基础 Echo，不启动观测组件）

```powershell
docker compose up -d --build
```

### 模式 B：基础演示 + 全量观测栈（Echo + OTel / Prometheus / Tempo / Grafana）

```powershell
docker compose --profile observability up -d --build
```

### 模式 C：完整演示 + 全量观测栈（Echo + Research Agent 真实模型 + 双 Worker 接管）

```powershell
docker compose -f compose.yaml -f compose.full-demo.yaml --profile observability up -d --build
```

## 3. 查看迁移与就绪状态

```powershell
docker compose logs runtime-migrate worker-migrate
docker compose ps
```

默认仅向宿主机回环暴露两个交互入口：
- **AgentScope Console**：`http://127.0.0.1:8088`
- **Grafana**（启用 `observability` profile）：`http://127.0.0.1:3000`（预置数据源 UID `agentscope-prometheus`、`agentscope-tempo` 及 `agentscope-overview` 仪表盘）

## 4. 运行自动验收脚本

```powershell
# 基础业务冒烟（探针、双 Worker、Echo、Nginx SSE 重连、Execution Explorer、Observability 快照）
.\smoke\smoke.ps1

# 全量观测链路验收（追加验证 Collector -> Prometheus 非空吞吐/成功率、Grafana 仪表盘与 Tempo 真实 Trace 检索）
.\smoke\smoke.ps1 -WithObservability

# 完整演示验收（追加验证 Research Agent 保存 Checkpoint/Effect 后强杀持租 Worker，备用 Worker 接管恢复）
.\smoke\smoke.ps1 -WithObservability -FullDemo
```

### 离线演练和浏览器复验

PowerShell 5.1 和 7 均可运行初始化脚本。可通过 `-EnvFile`、`-ConsolePort` 和 `-GrafanaPort` 分配独立凭证和回环端口。自定义环境文件请放在仓库外。Compose 和冒烟脚本要传入相同的文件和项目名。

以下命令在 `deploy/compose` 下运行。测试覆盖层清空两台 Worker 的模型凭证，并显式开启确定性模型。该组合验证租约丢失、另一台 Worker 加载原 Checkpoint、Effect 命中、最终录制与三条 Trace。它不验证外部模型服务或计费。

```powershell
$file = Join-Path $env:TEMP 'agentscope-rehearsal.env'
.\smoke\init-env.ps1 -EnvFile $file -ConsolePort 18088 -GrafanaPort 13000
docker compose --env-file $file -p rehearsal -f compose.yaml -f compose.full-demo.yaml -f compose.test-demo.yaml --profile observability up -d --build --wait
.\smoke\smoke.ps1 -EnvFile $file -ProjectName rehearsal -WithObservability -FullDemo
```

`-FullDemo` 会创建 Research 任务并强制退出持租 Worker。脚本核对 Console 端口和容器归属，验证后重新启动 Worker。只在隔离演示环境执行。若未叠加测试覆盖层且已配置 Provider 密钥，调用会产生真实模型请求。

使用已安装前端依赖与 Playwright 浏览器的环境，可继续对生产代理运行浏览器测试。该测试独立登录 Grafana，按 API 和记录规则各自的采样时刻重新计算吞吐量，并打开 Task 和 Attempt 的外部链接。使用本机 Edge 时可设置 `CONSOLE_BROWSER_CHANNEL=msedge`。

```powershell
$env:CONSOLE_COMPOSE_ENV = $file
Push-Location ../../console
try { pnpm exec playwright test --config playwright.compose.config.ts } finally { Pop-Location }
docker compose --env-file $file -p rehearsal -f compose.yaml -f compose.full-demo.yaml -f compose.test-demo.yaml --profile observability down
```

## 5. 停止、重启与清理

默认停止并保留 MySQL / Prometheus / Tempo / Grafana 数据卷（用于验证保留数据重启）：

```powershell
docker compose --profile observability down
docker compose --profile observability up -d
```

**破坏性操作（清空全部本地演示数据卷）**：

```powershell
docker compose --profile observability down -v
```
