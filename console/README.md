# AgentScope Console

Console 是独立部署的静态站点。Overview 展示匿名健康检查和当前 Owner 最近创建的任务。Tasks 支持查询、创建、取消和单任务实时事件。Workers、Executions 和 Observability 仍为预留页面。

## 切换语言

首次打开时，中文浏览器默认使用简体中文，其他浏览器使用英文。进入 **设置 → 界面语言**（**Settings → Language**），可在简体中文和 English 之间切换。选择立即生效，当前连接保持不变。

浏览器只在本地保存语言偏好。如果禁用了站点存储，切换仍然有效，刷新后会重新采用浏览器语言。日期按所选语言和本地时区显示，任务 ID、JSON 内容和接口参数保留原值。

## 本地启动

使用 [Node.js 24.22.1 LTS](.node-version) 和 [pnpm 10.30.3](package.json)。在仓库根目录执行以下命令。

```sh
cd console
pnpm install --frozen-lockfile
pnpm dev
```

打开 http://127.0.0.1:5173 。不启动 Runtime 也能使用导航和设置。要验证连接，另开终端按 [Runtime 启动说明](../runtime/README.md) 配置 MySQL、Owner 映射并迁移和启动服务。只验证连接或创建待领取任务时，无需启动 Worker。

1. 打开 **Settings**，在 **Connection details** 核对实际目标。开发服务器默认将同源 `/v1` 原样转发到 `http://127.0.0.1:8080`。如需更改固定上游，将 [.env.example](.env.example) 复制为 `.env.local`，修改 `CONSOLE_PROXY_TARGET` 后重启 Vite。该地址会公开给开发页面，禁止放入凭据。
2. 如需直连，填写服务根地址，点击 **Save address** 并确认目标。只允许 HTTPS 或回环 HTTP，省略 `/v1`、用户信息、查询和片段。跨域网关须允许页面来源、GET、POST 及 Authorization、Content-Type、Idempotency-Key、Last-Event-ID 请求头。保存地址不会发送认证请求。
3. 在 **Owner token** 输入服务端映射中的令牌，点击 **Test connection**。通过后显示最近验证时间。每次测试只发一条[只读请求](API.md)，不会定时检测。10 秒超时后可重试，等待中可取消。
4. 地址和主题可保存到本地。令牌只保留在当前页面内存。刷新、断开、取消、切换地址或认证失败后需要重新输入。切换 Owner 时输入新令牌再测试，旧会话缓存会清除。

## 跑通 echo 任务

1. 按 [Runtime 指南](../runtime/README.md) 配置独立 Worker 身份。执行 Runtime 和 Worker 两套迁移，启动 Runtime，再启动内置 echo Worker。录制表和调度表可使用同一个测试库。浏览器只填写 Owner 令牌。
2. 验证连接后进入 **Tasks → Create task**，检查 echo 示例，点击 **Confirm creation**。Worker 缺席或身份版本不匹配时任务可能停留在 pending。要观察取消，可设置 `{"delay_ms":45000}`，待 Attempt 开始后点击 **Cancel task** 并确认。cancel_requested 表示请求已受理，以详情终态为准。
3. 创建响应丢失时用 **Retry original request** 重发同一请求。编辑后提交将创建新任务。幂等窗口为 24 小时。刷新、切换身份或关闭表单会丢失待确认请求，请先核对列表再决定是否另建。
4. 状态筛选作用于当前 Owner 的全部任务。展开 **Filter and sort this page** 可按 Agent 类型精确匹配、按本地时间筛选创建时间或排序，范围仅为当前页，包含起点、不含终点。点击任务 ID 查看详情和最近 500 条事件。较早事件可按需补读。
5. 详情离开前自动关闭事件流。连接失败后按退避策略补读，连续失败后转为每 15 秒轮询。点击 **Reconnect** 手动恢复。查看结果和输入时注意周围环境，前端按常见敏感键遮盖，无法识别任意正文中的秘密。

Overview 仅统计最近创建的至多 20 项任务。Live 和 Ready 每 30 秒分别检查，不能用 Ready 单独判断 MySQL 或 Dispatcher 故障。未能获取最新数据时检查时间和过期提示。任务首屏与概览共享查询，后续页按需刷新。

## 检查与预览

以下命令均在 `console/` 执行。组件采用 shadcn/ui 的本地源码组织方式，配置见 [components.json](components.json)。公共控件基于 Radix 和 Tailwind CSS 4，样式变量集中在 [globals.css](src/styles/globals.css)。

```sh
pnpm lint
pnpm typecheck
pnpm test
pnpm build
pnpm preview
```

预览地址为 http://127.0.0.1:4173 。发布时单独部署 `dist/`，由同源网关优先转发 `/v1` 及其子路径、`/health/live` 和 `/health/ready`，保留 API 的状态码。对事件流禁用缓冲并允许长连接，网关空闲超时应高于心跳间隔。仅前端导航回退到 `index.html`。静态包默认请求当前站点的 origin，预览用 Vite 代理模拟网关。回退前端时恢复静态资源和对应代理配置即可。

## 真实联调

准备 Go 1.27、MySQL 8.0 和**专用空库**，测试会执行迁移。通过当前终端环境变量 `CONSOLE_E2E_DSN` 提供测试库的 Go MySQL DSN，格式为 `user:password@tcp(127.0.0.1:3306)/console_test`。不要使用业务库。让出本机 5173、4173 和 8080 端口。

```sh
pnpm exec playwright install chromium
pnpm test:e2e
```

已有 Edge 的本机也可设置 `CONSOLE_BROWSER_CHANNEL=msedge` 并跳过 Chromium 下载。脚本构建前端，启动开发与预览服务，编译 Runtime 与 Worker，完成两套迁移，生成两个临时 Owner 和独立 Worker 身份。接管测试会强制停止测试 Worker 并等待真实租约过期。请仅使用独立空库，避免 Worker 领取其他环境的任务。测试结束后关闭进程。本地自备的空库由创建者管理，CI 使用随任务释放的 MySQL 服务。认证测试只输出用例名、结果和定位信息，不保留网络跟踪、截图或视频。

## 排查

| 现象 | 检查方法 |
| --- | --- |
| Unauthorized | 401 时重新输入有效 Owner 令牌，403 时核对身份权限。健康检查通过无法证明令牌有效。 |
| 404 或 invalid_response | 检查网关是否重复追加 `/v1`，或将 API 请求回退到了首页。 |
| Unavailable | 核对有效目标、Runtime 就绪状态及网关跨域配置。服务恢复后点击 Retry。能看到 Request ID 时可据此查询服务日志。 |
| 刷新后地址未保存 | 检查浏览器是否允许站点存储，开发与预览使用不同的 origin。 |
| 浏览器用例启动失败 | 核对端口、浏览器安装、Go 版本和隔离库迁移权限。避免开启会记录凭据的调试选项。 |
