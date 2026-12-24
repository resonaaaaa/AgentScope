# AgentScope Console

Console 是独立构建的静态站点。M5.1 提供导航、主题和 Owner 连接验证。Overview 的统计区及四个业务模块暂时只说明功能范围。打开页面或切换模块不会读取任务。

## 本地启动

使用 [Node.js 24.22.1 LTS](.node-version) 和 [pnpm 10.30.3](package.json)。在仓库根目录执行以下命令。

```sh
cd console
pnpm install --frozen-lockfile
pnpm dev
```

打开 http://127.0.0.1:5173 。不启动 Runtime 也能使用导航和设置。要验证连接，另开终端按 [Runtime 启动说明](../runtime/README.md) 配置 MySQL、Owner 映射并迁移和启动服务。无需 Worker、模型密钥或 Recording 库。

1. 打开 **Settings**，在 **Connection details** 核对实际目标。开发服务器默认将同源 `/v1` 原样转发到 `http://127.0.0.1:8080`。如需更改固定上游，将 [.env.example](.env.example) 复制为 `.env.local`，修改 `CONSOLE_PROXY_TARGET` 后重启 Vite。该地址会公开给开发页面，禁止放入凭据。
2. 如需直连，填写服务根地址，点击 **Save address** 并确认目标。只允许 HTTPS 或回环 HTTP，省略 `/v1`、用户信息、查询和片段。跨域网关须允许页面来源、GET 及 Authorization 请求头。保存地址不会发送认证请求。
3. 在 **Owner token** 输入服务端映射中的令牌，点击 **Test connection**。通过后显示最近验证时间。每次测试只发一条[只读请求](API.md)，不会定时检测。10 秒超时后可重试，等待中可取消。
4. 地址和主题可保存到本地。令牌只保留在当前页面内存。刷新、断开、取消、切换地址或认证失败后需要重新输入。切换 Owner 时输入新令牌再测试，旧会话缓存会清除。

## 检查与预览

以下命令均在 `console/` 执行。组件采用 shadcn/ui 的本地源码组织方式，配置见 [components.json](components.json)。公共控件基于 Radix 和 Tailwind CSS 4，样式变量集中在 [globals.css](src/styles/globals.css)。

```sh
pnpm lint
pnpm typecheck
pnpm test
pnpm build
pnpm preview
```

预览地址为 http://127.0.0.1:4173 。发布时单独部署 `dist/`，由同源网关优先转发 `/v1` 及其子路径，保留 API 的状态码。仅前端导航回退到 `index.html`。静态包默认请求当前站点的 origin，预览用 Vite 代理模拟网关。回退前端时恢复静态资源和对应代理配置即可。

## 真实联调

准备 Go 1.27、MySQL 8.0 和**专用空库**，测试会执行迁移。通过当前终端环境变量 `CONSOLE_E2E_DSN` 提供测试库的 Go MySQL DSN，格式为 `user:password@tcp(127.0.0.1:3306)/console_test`。不要使用业务库。让出本机 5173、4173 和 8080 端口。

```sh
pnpm exec playwright install chromium
pnpm test:e2e
```

已有 Edge 的本机也可设置 `CONSOLE_BROWSER_CHANNEL=msedge` 并跳过 Chromium 下载。脚本构建前端，启动开发与预览服务，再从本仓库编译 Runtime、迁移、生成一次性 Owner 凭据并执行启停测试。测试结束后关闭进程。本地自备的空库由创建者管理，CI 使用随任务释放的 MySQL 服务。认证测试只输出用例名、结果和定位信息，不保留网络跟踪、截图或视频。

## 排查

| 现象 | 检查方法 |
| --- | --- |
| Unauthorized | 401 时重新输入有效 Owner 令牌，403 时核对身份权限。健康检查通过无法证明令牌有效。 |
| 404 或 invalid_response | 检查网关是否重复追加 `/v1`，或将 API 请求回退到了首页。 |
| Unavailable | 核对有效目标、Runtime 就绪状态及网关跨域配置。服务恢复后点击 Retry。能看到 Request ID 时可据此查询服务日志。 |
| 刷新后地址未保存 | 检查浏览器是否允许站点存储，开发与预览使用不同的 origin。 |
| 浏览器用例启动失败 | 核对端口、浏览器安装、Go 版本和隔离库迁移权限。避免开启会记录凭据的调试选项。 |
