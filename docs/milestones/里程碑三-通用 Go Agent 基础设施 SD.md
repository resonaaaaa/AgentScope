# 里程碑三：通用 Go Agent 基础设施 SDK

> 本文为阶段历史记录。当前入口见[公共 API](../reference/public-api.md)。

> **工程验收通过，2026-12-20。** M01–M08 的候选版本、证据和支持范围见 [M3 验收报告](../acceptance/M3验收报告.md)。公开版本安装待正式发布后验证。下文保留里程碑原始目标。

## 1. 目标与完成定义

在里程碑一（M1：核心录制与离线重放）和里程碑二（M2：轨迹检查、对比与回归评估）已经建立的能力基础上，M3 将 AgentScope 发展为一套**独立、框架无关、可扩展的 Go Agent 基础设施 SDK**。开发者可以将 AgentScope 作为 Go Module 引入自己的项目，通过显式 SDK API 接入任意自定义 Go Agent，并使用统一的执行记录、重放、检查、对比、评估与可观测性能力。

M3 的首要目标是适配任意 Go Agent。AgentScope 不规定 Agent 的内部组织方式，也不接管 Agent Loop、规划逻辑或工具调度策略。开发者继续使用自己的 Agent 实现和执行流程，只需在需要观测的执行边界显式调用 AgentScope API。对于只接入 Run 生命周期的 Agent，AgentScope 提供 Run 级别的记录；对于需要记录模型调用、工具调用及其中间过程的 Agent，开发者应在相应调用边界接入 SDK。

M3 以 Run 作为一次执行的统一入口。Run 管理执行生命周期，并提供 ModelCall、ToolCall 等具有明确语义的操作入口。模型调用允许开发者包装已有模型客户端，也允许直接使用 AgentScope 提供的 Model Provider Adapter；工具调用允许开发者包装已有的自定义工具，也允许使用 AgentScope 提供的 Tool Registry。两种接入方式应遵守一致的记录契约，使下游 Recording、Replay、Inspect、Diff 和 Evaluator 无须依赖具体客户端或工具的实现方式。

M3 还需要将 AgentScope 从当前以单次、顺序调用为主的执行模型，扩展到能够处理并行工具调用和流式执行。并行工具调用需要正确表达同一模型响应中的多个 ToolCall 及其组内关系，并记录各调用的实际生命周期；流式执行需要保留增量响应的消费语义，记录流式内容、工具调用参数增量、错误和取消等过程，并支持相应的 Replay。上述能力必须贯通 SDK、Recording、Replay 及 Inspect / Diff 等下游链路，不能只在 Provider Adapter 层提供接口。

完成 M3 需要同时满足：

1. **独立 SDK 接入**：外部 Go 项目可以通过 Go Module 引入 AgentScope，使用稳定且有明确边界的公共 API 接入自己的 Agent；接入过程不要求重写 Agent Loop，也不要求部署 AgentScope Runtime。
2. **统一执行记录**：开发者可以通过 Run 管理一次执行，并根据需要接入 ModelCall 和 ToolCall。包装用户已有客户端或工具，以及使用 AgentScope 内置适配器和工具注册能力，最终都产生语义一致的执行记录。
3. **多模型与工具扩展**：提供可扩展的 Model Provider Adapter 接入机制，保留现有 DeepSeek 适配器，并逐步支持更多模型提供商；提供统一的工具定义与注册、分发能力，同时允许用户继续使用自己的工具体系。
4. **并行工具调用**：支持一次模型响应包含多个 ToolCall 的情况，能够记录调用之间的组内关系、各自的开始与结束结果，并让 Replay、Inspect、Diff 和相关测试能力正确处理并行轨迹。
5. **流式执行**：支持模型流式响应及流式 ToolCall 参数生成，处理流式过程中的错误与取消；Recording 能保留必要的增量事件，Replay 能按流式消费语义重现响应，Inspect 和 Diff 能检查、比较相应轨迹。
6. **框架集成**：提供与核心 SDK 解耦的 Agent Framework Integration，并以 Eino 作为首个官方集成。集成层应映射框架能够暴露的执行信息，不要求核心 SDK 依赖 Eino。
7. **OpenTelemetry 集成**：提供 SDK 级 Tracing、Metrics 和 Context Propagation 能力，使 Run、模型调用和工具调用等执行信息能够接入 OpenTelemetry 生态。OpenTelemetry 用于运行时可观测性，继续与保存完整执行事实的 Recording 分工协作。
8. **SDK 产品化**：明确公共 API、扩展接口、配置、错误和资源生命周期契约；梳理持久化能力与具体存储实现的边界；提供独立接入示例、API 文档、测试及版本兼容约定。

M3 完成后，一个独立的 Go Agent 项目应当能够在保留自身执行循环和工具调度方式的前提下接入 AgentScope，使用模型与工具适配能力，记录并重放包含并行工具调用和流式响应的执行过程，继续使用 M2 提供的 Inspect、Diff、Evaluator 与 Regression 能力，并将运行时观测数据导出到 OpenTelemetry。整个过程不依赖 AgentScope 的异步 Runtime 或 Worker 服务。

---

## 2. 范围边界

### 本里程碑交付

- **独立 Go SDK 与通用 Agent 接入**：建立面向外部开发者的公共 SDK 入口和显式接入 API；以 Run 管理执行生命周期，并提供 ModelCall、ToolCall 等操作入口；保留自定义 Agent 的执行控制权。
- **双路径模型接入**：支持包装用户已有的模型客户端，也支持通过 AgentScope 提供的 Model Provider Adapter 直接发起模型调用。两条路径使用一致的记录语义。
- **双路径工具接入**：支持包装用户已有的自定义工具，也提供统一的 Tool Registry，供开发者注册和调用工具。Tool Registry 负责工具定义、注册与分发，不承担 Agent 的规划和执行循环。
- **多模型提供商适配**：保留 DeepSeek，建立可扩展的 Provider Adapter 机制，并增加其他模型提供商。具体提供商名单、支持范围与优先级在后续设计中确定。
- **并行工具调用**：扩展执行记录和相关领域模型，使一次模型响应中的多个 ToolCall 能够被正确表示、记录、重放和分析。
- **流式执行**：扩展模型调用接口和事件模型，支持流式响应、流式工具调用参数、取消与错误处理，并打通 Recording、Replay 和分析链路。
- **Agent Framework Integration**：提供独立的框架集成模块，首先完成 Eino 集成；核心 SDK 不依赖具体 Agent 框架。
- **OpenTelemetry**：提供 SDK 级 Trace、Metric 和上下文传播集成；分布式 Worker 环境下的观测扩展留待 M4。
- **现有调试能力延续**：M1 的 Recording / Replay 和 M2 的 Inspect / Diff / Evaluate / Regression 能力继续可用，并扩展到并行工具调用和流式执行产生的轨迹。
- **SDK 文档与示例**：提供自定义 Agent 接入示例、Eino 集成示例、Provider 与 Tool 扩展示例，以及公共 API 的使用说明。

### 非目标

以下能力不纳入 M3，留待 M4 或后续版本：

- 独立 Agent Runtime Server，以及由 AgentScope 托管 Agent 执行的运行模式。
- 异步任务提交、任务队列、调度器和 Worker 管理。
- Worker 心跳、租约、任务领取与分布式并发控制。
- Checkpoint、Worker 崩溃后的执行恢复，以及跨进程故障恢复协议。
- 面向异步 Run 的事件订阅与 SSE 断线续传。
- 分布式 Worker 之间的 OpenTelemetry Context 传播与 Runtime / Worker 关联观测。

M3 的流式执行指 SDK 对模型流式响应及其记录、重放和分析的支持。它不要求 M3 提供异步 Runtime 的任务事件订阅服务。同步 Agent 是否需要额外提供 HTTP/SSE 输出适配，以及该适配的具体范围，留待 SDK 与传输层设计时确定。

---

## 3. 架构原则

1. **Agent 控制权归开发者所有**：AgentScope 提供执行观测和基础设施能力，不规定 Agent Loop、规划方式、状态管理或工具调度策略。显式 SDK API 是主要接入方式。
2. **Run 是统一执行入口**：一次 Agent 执行通过 Run 建立生命周期。ModelCall、ToolCall 等操作由 Run 提供统一入口，以便维护操作与 Run 的关联，并统一进入记录链路。具体操作实现可以委托给内部组件。
3. **接入方式与记录语义分离**：用户自有模型客户端、内置 Provider Adapter、自定义工具和 Tool Registry 可以采用不同的执行实现，但应产生一致的领域记录。下游分析与重放不应依赖调用来自哪一种接入路径。
4. **模型适配与框架集成分离**：Model Provider Adapter 负责连接模型提供商并转换协议；Agent Framework Integration 负责把特定框架暴露的执行过程接入 SDK。两者属于不同扩展边界，核心 SDK 不依赖具体 Provider 或 Agent 框架。
5. **并行与流式语义贯穿全链路**：并行工具调用和流式执行必须在 SDK、事件模型、Recording、Replay、Inspect 和 Diff 中保持一致的语义。不能只在适配器层增加接口，却让下游继续假设单调用或完整响应。
6. **Recording 与 OpenTelemetry 分工明确**：Recording 保存支持 Replay、Diff 和 Regression 所需的执行事实；OpenTelemetry 提供运行时 Trace、Metrics 和上下文传播。采样、导出或后端存储策略不能取代 Recording 的完整性要求。
7. **公共 API 与内部实现分离**：面向 SDK 使用者的类型和扩展契约需要经过明确设计。现有领域包不因其位于模块根目录就自动成为稳定公共 API；具体哪些包公开、哪些留在内部实现层，在 M3.1 中梳理并确定。

---

## 4. 与 M4 的关系

M3 交付可嵌入现有 Go 服务的 SDK。调用方仍然负责启动和运行 Agent，AgentScope 在进程内提供接入、记录、重放和可观测性能力。

M4 在此基础上增加独立 Runtime，将 Agent 执行提升为可提交、调度和管理的异步任务，并处理 Worker 故障与执行恢复。M4 可以复用 M3 的 SDK、Provider Adapter、Tool Registry、执行记录和可观测性能力，但不应成为使用 M3 SDK 的前置条件。

| 能力 | M3 | M4 |
| --- | --- | --- |
| 独立 Go SDK | 核心交付 | 继续使用 |
| 任意自定义 Go Agent 接入 | 核心交付 | 继续支持 |
| Model Provider Adapter | 核心交付 | 复用 |
| Tool Registry 与自定义工具包装 | 核心交付 | 复用 |
| Eino 等框架集成 | 核心交付 | 复用 |
| 并行工具调用 | 核心交付 | 复用 |
| 模型流式执行与流式 Replay | 核心交付 | 复用 |
| SDK 级 OpenTelemetry | 核心交付 | 扩展到分布式执行 |
| 异步任务与 Worker | 不纳入 | 核心交付 |
| Checkpoint 与故障恢复 | 不纳入 | 核心交付 |
| 异步 Run SSE 订阅 | 不纳入 | Runtime 能力 |

---

## 5. 后续设计范围

本文先固定 M3 的总体目标、核心能力和 M4 边界。以下内容尚未完成具体设计，不应在实施时自行假定：

1. **Public SDK API**：`Scope`、`Run`、`RunOptions`、`ModelCall`、`ToolCall` 等公开类型的方法签名、错误语义、并发安全和资源生命周期。
2. **接入与记录边界**：用户已有模型客户端和工具的包装方式；内置 Provider Adapter 与 Tool Registry 的装配方式；如何避免同一次调用重复经过 Recording 边界。
3. **Provider 契约**：统一请求与响应模型、Provider 特有能力的表达方式、错误映射、Usage 语义及具体 Provider 的支持优先级。
4. **并行工具调用模型**：同一模型响应中多个 ToolCall 的组内关系、并发执行与事件顺序的表达、部分失败和取消语义，以及 Replay / Diff 的对应规则。
5. **流式事件模型**：Chunk 类型、消息与 ToolCall 参数增量的组装规则、流结束标记、错误和取消状态、Usage 获取方式，以及流式 Replay 的消费契约。
6. **Recording 与存储演进**：并行和流式事件的持久化方式、事件顺序与关联字段、Snapshot Schema 兼容策略，以及公共 SDK 对存储能力的依赖边界。
7. **Framework Integration**：Eino 可暴露的生命周期和操作信息、集成包边界，以及框架本身无法暴露的信息如何处理。
8. **OpenTelemetry**：Span 层级、Attributes、Metrics、Context Propagation 和 Exporter 配置；敏感载荷不得因观测导出而绕过既有保护规则。
9. **HTTP / SSE 边界**：同步流式 Agent 是否需要 HTTP/SSE 传输适配，以及它与 M4 异步 Run 事件订阅的职责区别。
10. **兼容与发布策略**：公共 API 的稳定性承诺、Go Module 版本策略、旧 Snapshot 的读取兼容和迁移要求。

这些事项将在后续 M3 设计阶段逐项确认，再形成具体的实施阶段、交付物和验收标准。
