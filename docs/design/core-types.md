# AgentScope 核心类型与实现参考

> **文档定位**：本文档按功能层次记录 AgentScope **已实现**的核心类型、接口、方法签名及其设计原因。M1 的设计背景见 [M1设计草案.md](./M1设计草案.md)，M2.1 的契约与后续待实施部分见 [M2设计草案.md](./M2设计草案.md)。本副本依据当前工作区代码更新，供核对后合并。

# 第一层：核心领域层（`agentscope/`）

### Message
```go
type Message struct {
    Role    Role
    Content string
    ToolCalls []ToolCall
    ToolCallID string
}
```
Message 是模型请求中的消息结构，包含角色、内容以及可能的工具调用信息。`ToolCalls` 是一个数组，表示在该消息中Assistant调用的工具，而 `ToolCallID` 用于唯一标识该工具调用。

---
`Role`是一个字符串类型，表示消息的角色，可以是用户、助手或系统。
```go
type Role string
const (
    RoleUser      Role = "user"
    RoleAssistant Role = "assistant"
    RoleSystem    Role = "system"
    RoleTool      Role = "tool"
)
```

---
`ToolCall` 是一个结构体，表示在消息中调用的工具信息。
```go
type ToolCall struct {
    ID        string
    Name      string
    Arguments json.RawMessage
}
```

---
`ToolCallID` 是工具结果消息中的字符串字段，引用对应 `ToolCall.ID`；工具调用本身的标识由 `ToolCall.ID` 保存。

## ModelRequest
```go
type ModelRequest struct {
    Model      string
    Messages   []Message
    Tools      []ToolDefinition
    Parameters ModelParameters
}
```

模型生成结果不仅取决于 Messages，还取决于：
- 使用哪个模型；
- 可以调用哪些工具；
- Temperature；
- 最大输出 Token 数；
- Tool Choice 等生成参数。

### Tool相关
`ToolDefinition` 是一个结构体，表示模型可见的工具定义。
```go
type ToolDefinition struct {
    Name        string
    Description string
    Parameters  json.RawMessage
}
```
与`ToolExecutor`不同，`ToolDefinition`只包含工具的定义信息，而不包含执行逻辑。

---
`ToolExecutor` 执行一个已选定的工具。工具名称由 Registry 用于查找执行器，因此执行器只接收上下文和参数：
```go
type ToolExecutor interface {
    Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error)
}
```
我们使用 `json.RawMessage` 作为参数和返回值类型，以便工具实现可以自由解析和生成 JSON，而不受具体结构的限制。

`RegisteredTool` 把模型可见的定义和实际执行器组合为一个注册单元：
```go
type RegisteredTool struct {
    Definition ToolDefinition
    Executor   ToolExecutor
}
```

`ToolRegistry` 以工具名为键，使用单一 `map[string]RegisteredTool` 管理注册单元：
```go
type ToolRegistry struct {
    tools map[string]RegisteredTool
}
```

Registry 提供以下操作（方法签名）：
```go
Register(tool RegisteredTool) error
Definitions() []ToolDefinition
Execute(ctx context.Context, name string, arguments json.RawMessage) (json.RawMessage, error)
```

- `Register` 使用 `tool.Definition.Name` 作为键，拒绝空名称和重复名称；在注册边界验证 `tool.Definition.Parameters` 是合法 JSON。JSON Schema 的完整语义校验暂缓。
- `Definitions` 返回按工具名排序的独立切片，使模型请求中的工具顺序稳定；返回的定义是副本，`Parameters` 的底层字节也需复制，避免调用方修改 Registry 中的定义。
- `Execute` 按名称查找注册单元并调用其 `Executor.Execute(ctx, arguments)`；未找到时返回明确的 `ErrToolNotFound`，调用方可用 `errors.Is` 识别。Registry 负责发现未知工具；Agent Runner 决定遇到该错误后终止、反馈给模型或采取其他执行策略。

工具参数和执行结果均使用 `json.RawMessage`。调用方传入的参数与工具实现返回的结果需遵守合法 JSON 约定；该类型本身不保证内容合法。

---
```go
type ModelParameters struct {
    Temperature *float64
    TopP        *float64
    MaxTokens   *int
    ToolChoice  ToolChoice
}
```
`ModelParameters` 是一个结构体，表示模型生成的参数，包括温度、TopP、最大输出 Token 数以及工具选择策略。

`Temperature`、`TopP`、`MaxTokens` 是指针类型，目的是与输入为零值的情况区分开来，便于在序列化时省略未设置的参数。

`ToolChoice` 控制模型是否调用工具；未设置时由模型提供商决定默认行为。
```go
type ToolChoice string

const (
    ToolChoiceNone     ToolChoice = "none"     // 不调用工具
    ToolChoiceAuto     ToolChoice = "auto"     // 模型自行决定
    ToolChoiceRequired ToolChoice = "required" // 必须调用工具
)
```

### ModelRequest 对 Replay的意义
假设首次录制的 ModelRequest 中包含了一个工具调用，Replay 时需要确保模型请求与录制时完全一致，包括工具调用的参数和顺序。任何偏离都会导致 Replay 失败，从而保证了模型生成结果的可复现性。
```go
Model: deepseek-flash

Tools:
    get_inventory
    get_product_info

Messages:
    System: ...
    User: 查询 P1001
```
如果Replay时Agent修改了Model，即使工具调用和消息内容完全一致，也会导致Replay失败，因为模型的行为可能不同。

## ModelResponse

模型的响应不只有文本。

它至少可能包含两种情况：
情况 A：模型要求调用工具
```json
{
  "role": "assistant",
  "tool_calls": [
    {
      "id": "call_123",
      "name": "get_product_info",
      "arguments": "{\"product_id\":\"P1001\"}"
    }
  ]
}
```

情况 B：模型给出最终答案
```json
{
  "role": "assistant",
  "content": "商品 P1001 符合采购标准。"
}
```

所以，ModelResponse 包含了模型的完整响应信息，包括消息、完成原因和使用情况。
```go
type ModelResponse struct {
    Message      Message
    FinishReason FinishReason
    Usage        *Usage
}
```

`Usage` 保存提供商返回的 Token 用量；未返回时 `Usage` 为 `nil`。
```go
type Usage struct {
    PromptTokens     int
    CompletionTokens int
    TotalTokens      int
}
```

---


为什么响应里面直接包含 Message？

因为模型响应本身就是一条 Assistant Message。

Agent 可以直接将它追加到对话历史：
```go
response, err := model.Generate(ctx, request)
if err != nil {
    return err
}

request.Messages = append(
    request.Messages,
    response.Message,
)
```

---
```go
type FinishReason string

const (
    FinishReasonStop     FinishReason = "stop"
    FinishReasonToolCall FinishReason = "tool_calls"
    FinishReasonLength   FinishReason = "length"
)
```
模型结束一次生成，不代表 Agent 任务结束。

例如：
`FinishReason = tool_calls`表示模型希望 Agent 执行工具。

而：
`FinishReason = stop`表示模型正常结束本次生成。

Runner 需要结合响应中的 ToolCalls 和 FinishReason 判断下一步行为。

## Model
Model是所有模型的抽象接口，定义了模型的调用契约，我们希望所有模型都遵循这个接口，无论是deepseek、chatgpt还是用来测试的fake-model。
```go
type Model interface {
    Generate(
        ctx context.Context,
        request ModelRequest,
    ) (ModelResponse, error)
}
```

## 架构
```
ModelRequest:Model + Messages + Tools + Parameters
   ↓
Model.Generate()：统一调用接口
    ↓
ModelResponse：Assistant Message + FinishReason + Usage
    ↓
Message:追加到对话历史，供下一次模型请求使用
```

### ErrorKind 与 SemanticError（`agentscope/errors.go`）

```go
type ErrorKind string

const (
    ErrorKindUnknown   ErrorKind = "unknown"
    ErrorKindCanceled  ErrorKind = "canceled"
    ErrorKindTimeout   ErrorKind = "timeout"
    ErrorKindTransport ErrorKind = "transport"
    ErrorKindProvider  ErrorKind = "provider"
    ErrorKindProtocol  ErrorKind = "protocol"
    ErrorKindTool      ErrorKind = "tool"
    ErrorKindAgent     ErrorKind = "agent"
    ErrorKindRecording ErrorKind = "recording"
)

type SemanticError interface {
    error
    ErrorKind() ErrorKind
    ErrorCode() string
}
```

- **设计原因**：Provider、Tool、Recording 与 Replay 跨边界传递错误时，若依赖具体 Go 错误类型（如 `*deepseek.APIError`）会导致录制/重放耦合具体厂商包；若依赖 `Error()` 文本则极易因文案微调而破坏语义比较。`SemanticError` 以稳定的 `Kind` 和 `Code` 承载可序列化、可跨进程比较的错误语义。

# 第二层：Agent 执行层（`internal/demoagent/`）

### Agent 与 AgentConfig

```go
type AgentConfig struct {
    MaxModelCall int                        // 单次 Run 最大模型调用次数（0 时默认 10）
    Timeout      time.Duration              // 整次 Agent.Run 的超时上限（0 表示不额外限时）
    ModelName    string                     // 写入 ModelRequest.Model 的目标模型名
    Parameters   agentscope.ModelParameters // 透传给模型的采样与工具选择参数
    SystemPrompt string                     // 对话开头的系统提示词（为空时省略）
}

type Agent struct {
    model    agentscope.Model         // 底层模型或录制/重放适配器
    registry *agentscope.ToolRegistry // 已注册工具集合（只读提供定义并按名执行）
    config   AgentConfig              // 当前 Agent 运行配置
}

func NewAgent(model agentscope.Model, registry *agentscope.ToolRegistry, config AgentConfig) *Agent
func (a *Agent) Run(ctx context.Context, input string) (agentscope.Message, error)
```

| 方法 | 职责与实现说明 |
| --- | --- |
| `NewAgent` | 注入 `agentscope.Model`、`*agentscope.ToolRegistry` 与 `AgentConfig`，构造并返回 `*Agent`。 |
| `Run` | 先校验 `model`、`ctx`、`MaxModelCall >= 0`、`Timeout >= 0`，按 `Timeout > 0` 派生超时 Context 并初始化消息历史（可选 `SystemPrompt` + `User`）；随后最多循环 `MaxModelCall`（`0` 时默认 `10`）轮，每轮从 `registry.Definitions()` 获取工具定义并调用 `model.Generate`，校验返回角色为 `assistant` 并追加到历史：若 `FinishReasonStop` 且无待执行工具调用则返回最终消息；若 `FinishReasonToolCall` 则校验单工具调用与 `ID` 非空，通过 `registry.Execute` 执行工具并校验返回值合法 JSON 后追加 `RoleTool` 消息；遇到 `FinishReasonLength` 或未知原因则立即返回对应错误。 |

- **哨兵错误**：包内定义了 `ErrNoModel`、`ErrNilContext`、`ErrInvalidMaxModelCall`、`ErrInvalidTimeout`、`ErrModelGeneration`、`ErrInvalidModelRole`、`ErrPendingToolCalls`、`ErrMaxModelCall`、`ErrMissingToolCalls`、`ErrMultipleToolCalls`、`ErrNoToolRegistry`、`ErrToolExecution`、`ErrMissingToolCallID`、`ErrInvalidToolResult`、`ErrModelMaxLength`、`ErrUnsupportedFinishReason`，调用方可通过 `errors.Is` 精确识别。
- **关键设计原因**：
  - **字段命名 `MaxModelCall`（默认 `10`）**：直接限制单次 `Run` 中模型生成次数。若达到最后一次迭代（`callCnt == maxModelCall-1`）时模型仍返回 `FinishReasonToolCall`，`Run` 会直接返回 `ErrMaxModelCall` 而不执行该工具调用，避免产生外部工具调用后却没有机会再让模型生成最终回答。
  - **单轮单工具约束**：遇到 `len(ToolCalls) > 1` 返回 `ErrMultipleToolCalls`，确保 M1 阶段严格按顺序执行工具调用。
  - **稳定工具定义顺序**：每轮通过 `a.registry.Definitions()` 获取按名称排序的独立副本，保证重放时 `ModelRequest.Tools` 的顺序与内容确定性一致。
  - **安全边界**：`AgentConfig` 不保存 API Key 等敏感信息，敏感凭证仅由组装层注入底层 Client。

# 第三层：Model Provider 层（`provider/deepseek/`）

## 内部协议 DTO（`provider/deepseek/types.go`）

包内定义了非导出的 DeepSeek 请求与响应 DTO：`deepSeekRequest`、`deepSeekThinking`、`deepSeekMessage`、`deepSeekTool`、`deepSeekFunction`、`deepSeekToolCall`、`deepSeekCallFunction`、`deepSeekResponse`、`deepSeekChoice`、`deepSeekUsage`。

- **设计原因**：将厂商协议结构严格隔离在 `provider/deepseek` 内部，Agent Runner、Recording 与 Replay 只处理 `agentscope` 领域类型，避免第三方协议细节渗入录制与重放契约。

## Client 与 APIError（`provider/deepseek/client.go`）

```go
type APIError struct {
    StatusCode   int    // HTTP 状态码
    ProviderType string // DeepSeek 返回的错误类型
    Code         string // DeepSeek 返回的错误码（已脱敏）
    Message      string // DeepSeek 返回的错误消息（已脱敏，缺失时用兜底文本）
    cause        error  // 内部解析失败原因（如 ErrInvalidResponse）
}

var _ agentscope.SemanticError = (*APIError)(nil)

func (e *APIError) ErrorKind() agentscope.ErrorKind // 返回 agentscope.ErrorKindProvider
func (e *APIError) ErrorCode() string               // 返回 "deepseek.http.<status>" 或 "deepseek.http.unknown"
func (e *APIError) Error() string
func (e *APIError) Unwrap() error

var (
    ErrInvalidResponse  = errors.New("invalid DeepSeek response")
    ErrResponseTooLarge = errors.New("DeepSeek response exceeds size limit")
)

type Client struct {
    httpClient       *http.Client // 复用的 HTTP 客户端（已禁用自动重定向）
    apiKey           string       // 注入的 Bearer API Key（不对外暴露）
    baseURL          string       // 校验后的 HTTPS 服务根地址
    maxResponseBytes int64        // 单次响应体读取上限（默认 8 MiB）
}

func NewClient(apiKey, baseURL string, httpClient *http.Client) (*Client, error)
func (c *Client) createChatCompletion(ctx context.Context, request deepSeekRequest) (deepSeekResponse, error)
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `APIError.ErrorKind` | 实现 `SemanticError`，固定返回 `agentscope.ErrorKindProvider`。 |
| `APIError.ErrorCode` | 实现 `SemanticError`，返回 `deepseek.http.<StatusCode>`（接收者为 `nil` 时返回 `deepseek.http.unknown`）。 |
| `APIError.Error` | 拼接 HTTP 状态码、`ProviderType`、`Code` 与 `Message`，用于可读诊断。 |
| `APIError.Unwrap` | 返回内部 `cause`（如 `ErrInvalidResponse`），支持 `errors.Is`/`errors.As` 检查底层解析原因。 |
| `NewClient` | 校验 `apiKey` 非空且无首尾空白、解析并校验 `baseURL`（为空时使用 `https://api.deepseek.com`，强制 `https` 且不允许用户信息/Query/Fragment）；若 `httpClient == nil` 则创建默认 `30s` 超时 Client，复制一份 `http.Client` 并禁止自动跟随重定向，设置默认响应上限 `8 MiB`。 |
| `createChatCompletion` | 校验 `Client`、`ctx` 非空及非流式请求，序列化 `deepSeekRequest` 并携带 `Bearer` 认证发送 `POST /chat/completions`；以 `io.LimitReader(body, maxResponseBytes+1)` 读取响应体（超限返回 `ErrResponseTooLarge`），非 2xx 状态码及 HTTP 200 中携带非空 `error` 字段均调用 `parseAPIError` 返回 `*APIError`，否则解码为 `deepSeekResponse`。 |
| `parseAPIError` / `redactAPIKey` | 解析响应体中的 `error` 对象（`type`、`code`、`message`），解析失败时保留状态码兜底信息并挂载 `cause = ErrInvalidResponse`；对所有提取出的文本执行 `redactAPIKey`，将 `apiKey` 替换为 `[REDACTED]`。 |

- **关键设计原因**：
  - **严格传输安全校验**：`NewClient` 拒绝空/含首尾空白的 `apiKey`，要求 `baseURL` 必须为合法 `https` URL 且无用户信息、Query 或 Fragment；同时复制 `httpClient` 并设置 `CheckRedirect` 返回 `http.ErrUseLastResponse`，防止 HTTP 重定向意外泄露 `Authorization` 头。
  - **受限响应体读取**：默认响应上限为 `8 MiB`（`defaultResponseSize = 8 << 20`），通过 `io.LimitReader(body, limit+1)` 区分“刚好达到上限”和“超出上限（`ErrResponseTooLarge`）”。
  - **统一错误解析与脱敏**：`createChatCompletion` 同时检查非 2xx 状态码与 HTTP 200 响应体中的 `error` 字段；`parseAPIError` 调用 `redactAPIKey` 将错误字段中可能出现的 `apiKey` 替换为 `[REDACTED]`。`APIError.ErrorCode()` 使用固定格式 `deepseek.http.<status>` 而非直接透传 Provider 原始 `Code`，保证跨版本的语义稳定性。

## Adapter（`provider/deepseek/adapter.go`）

```go
type Adapter struct {
    client *Client // 底层 DeepSeek HTTP 客户端
}

var _ agentscope.Model = (*Adapter)(nil)

func NewAdapter(client *Client) (*Adapter, error)
func (a *Adapter) Generate(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error)
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `NewAdapter` | 校验 `client != nil` 并返回实现 `agentscope.Model` 的 `*Adapter`。 |
| `Generate` | 依次调用 `toDeepSeekRequest` 转换请求、`client.createChatCompletion` 发起调用、`toDeepSeekResponse` 转换响应，任一步失败立即包装返回错误。 |
| `toDeepSeekRequest` | 校验模型名、非空 `Messages` 与 `ToolChoice`，将 `System`/`User`/`Tool`/`Assistant` 消息及 `ToolDefinition` 映射为 DeepSeek DTO，固定设置 `Thinking: {Type: "disabled"}` 与 `Stream: false`，并校验工具参数均为合法 JSON 对象。 |
| `toDeepSeekResponse` | 校验 `len(Choices) == 1`、消息角色为 `assistant`、无意外 `ToolCallID` 且 `reasoning_content` 非空时直接拒绝，映射 `FinishReason`（校验 `stop`/`length` 无挂起 `ToolCalls`、`tool_calls` 至少含一项调用），将 `function.arguments` 解析校验为 JSON 对象，并在存在 `Usage` 时映射 Token 用量。 |

- **关键设计原因**：
  - `toDeepSeekRequest` 显式写入 `Thinking: deepSeekThinking{Type: "disabled"}` 与 `Stream: false`，并在发送前校验角色、工具字段与 JSON 对象参数合法性。
  - `toDeepSeekResponse` 严格要求 `len(Choices) == 1`、角色为 `assistant`、拒绝未关闭的 `reasoning_content`（不静默丢弃）、保证非空 `ToolCalls` 与 `FinishReason` 一致，并将字符串形式的 `function.arguments` 校验为合法 JSON 对象，拒绝把协议异常静默降级为空响应。

# 第四层：Recording 录制层（`recording/`）

## 已确认的基础与验证边界

以下是 Recording 的设计与当前实现。`cmd/demo` 支持 `live`、`record`（默认）和 `replay` 三种模式，其中 `record` 与 `replay` 通过 `AGENTSCOPE_MYSQL_DSN` 连接 MySQL，终端输出 Agent 最终结果与 `Run ID`。Replay 包的接口与实现见第六层。

## 总体框架与装配边界

Recorder 在 Model 和 ToolExecutor 的接口边界录制调用：`RecordingModel` 装饰一个 `agentscope.Model`，`RecordingToolExecutor` 装饰一个 `ToolExecutor`。装配发生在 composition root，由集成层选择 Live、Record 或 Replay。Agent 使用 Model 和 ToolRegistry 的既有接口；Agent 与 Provider 均不依赖 recorder。工具仍按已有 Registry 规则查找，录制装饰器放在实际执行器外层。

录制模式的主要调用与写入路径如下：

```mermaid
flowchart LR
    R["RecordRun<br/>StartRun / FinishRun"] --> A["Agent.Run"]
    A --> M["RecordingModel"]
    A --> T["ToolRegistry → RecordingToolExecutor"]
    M --> PM["真实 Model"]
    T --> PT["真实工具"]
    R -->|运行开始与结束| S["InMemoryRecorder<br/>Run + 有序事件"]
    M -->|调用开始与结束| S
    T -->|调用开始与结束| S
```

Live 模式直接使用真实 Model 和工具；Replay 使用替代实现消费历史记录，不发起真实 Model 或工具调用。录制时保留的请求和结果用于 Replay 阶段交互匹配；具体匹配与校验规则见第六层（`replay/`）。内存记录随进程退出而丢失，MySQL Recorder 必须在真实调用之前确认 `Started` 已提交。

## 调用事件与完整交互

每次 Model 或 Tool 调用使用 append-only 的两条事件：

1. `Started`：保存请求或参数、`CallID`、时间；确认写入后才允许调用底层实现。
2. `Finished`：保存对应的结果或错误、相同 `CallID`、时间；确认写入后才允许把结果交给 Agent。

当前实现用 `ExecutionEvent` 保存事件，并在内存 Recorder 中分配序号、检查调用 ID 配对与重复使用。Replay 层在 `NewSession` 中仍会独立检查记录结构和事件顺序；状态字段不能代替这些校验。

### 写入失败的语义

采用 fail-closed：

- `Started` 写失败时，禁止底层 Model 或工具调用，并返回记录错误。
- `Finished` 写失败时，不向 Agent 交付底层响应或结果，终止后续执行。底层调用若已发生，其外部效果无法撤销。
- `Agent.Run` 成功后，若 `RunFinished` 写失败，外层 Record Mode 仍返回失败，不能把该次运行作为完整记录交付 Replay。

可完整记录的业务失败可以 Replay；记录不完整则拒绝。上述约束描述 Record Mode 对外的行为，不承诺每次故障后的状态更新都成功落库。

## Run 与两种状态

`RunStatus` 表示 Agent Loop 的实际运行结果：`running`、`succeeded`、`failed`。录制错误若使 Agent Loop 提前终止，Run 也记为 `failed`，即使底层 Model 或工具本身没有报错。`RecordingStatus` 独立表示记录完成情况：`pending`、`complete`、`failed`。两者分别单向变化；M1 不恢复失败的记录。`pending` 只表示尚未确认完整记录，**不表示 Agent 仍在执行**。

状态转换按各自维度进行：Run 从 `running` 进入 `succeeded` 或 `failed`；Recording 从 `pending` 进入 `complete` 或 `failed`，不从终态回退。Agent 的成功或业务失败若连同运行结束都已完整记录，Recording 均可为 `complete`；是否可 Replay 仍须检查记录结构与事件顺序。

```go
// recording/run.go 中已实现；持久化映射留待后续阶段。
type Run struct {
    ID              string
    AgentType       string
    AgentVersion    string
    Input           string
    Config          json.RawMessage
    Status          RunStatus
    RecordingStatus RecordingStatus
    Output          *agentscope.Message
    Error           *RecordedError
    RecordingError  *RecordedError
    StartedAt       time.Time
    FinishedAt      *time.Time
    LastSequence    uint64
}
```

`Error` 只记录 Agent 的业务或调用失败，`RecordingError` 记录录制失败，两者原因不同。仅有录制错误且它使 Agent Loop 提前终止时，Run 为 `failed`，`Error` 为 `nil`，录制状态也为 `failed`；业务错误与录制错误同时出现时分别写入两个错误字段。若 Agent Loop 已成功而 `RunFinished` 写失败，Record Mode 对外仍失败；故障可能阻止最终状态写入，不能承诺存储中的 Run 一定为 `failed`。

`Config` 由集成层显式构建 Agent 配置快照，Recorder 不理解具体 Agent 实现。快照不能保存 API Key、HTTP Client、DB 连接等秘密或运行时对象。M1 仅针对 demo Agent 的版本，不提前设计 Agent factory、插件机制或配置迁移。下面是示意内容，字段命名与序列化形式 在实现时核对：

```json
{
  "agent_type": "demo-agent",
  "agent_version": "v1",
  "model_name": "deepseek-flash",
  "max_model_call": 6,
  "timeout_ms": 90000,
  "system_prompt": "...",
  "parameters": {"tool_choice": "auto"}
}
```

## 统一错误契约与记录错误

在 `agentscope/errors.go` 定义跨边界的错误语义。具体错误仍由各模块实现，Recorder 只依赖通用接口，不导入 DeepSeek 等 Provider 包。

```go
type ErrorKind string

// 取值：unknown、canceled、timeout、transport、provider、
// protocol、tool、agent、recording。
type SemanticError interface {
    error
    ErrorKind() ErrorKind
    ErrorCode() string
}
```

这些分类已在 `agentscope/errors.go` 中定义为 `ErrorKindUnknown`、`ErrorKindCanceled`、`ErrorKindTimeout`、`ErrorKindTransport`、`ErrorKindProvider`、`ErrorKindProtocol`、`ErrorKindTool`、`ErrorKindAgent`、`ErrorKindRecording`。DeepSeek `APIError` 实现了 `SemanticError`，`ErrorKind()` 返回 `provider`，`ErrorCode()` 返回 `deepseek.http.<status>`，并有编译期接口检查。该代码不直接透传 Provider 原始 `Code` 字段。第三方错误可在集成层包装为 `SemanticError`，Recorder 不直接依赖第三方错误类型。

`recording/error.go` 保存独立于 Go 错误链的记录形态：

```go
type RecordedError struct {
    Kind    agentscope.ErrorKind `json:"kind"`
    Code    string               `json:"code,omitempty"`
    Message string               `json:"message"`
}

func RecordError(err error) *RecordedError
```

`RecordError(nil)` 返回 `nil`。非空错误先用 `errors.As` 查找 `WriteError`，再用 `errors.Is` 判断标准 `context.Canceled` 和 `context.DeadlineExceeded`，随后查找其他 `SemanticError`（若其 `ErrorKind()` 为空则降级为 `unknown`），普通错误降级为 `unknown`。联合错误中录制失败优先用于整体错误分类；Run 快照仅在存在独立运行错误时写入 `Error`，录制错误写入 `RecordingError`。当前 `Message` 使用固定诊断文本，不保存原始 `err.Error()`；语义比较使用 `Kind` / `Code`，不依赖消息文本。集成层仍须保证自定义 `ErrorCode()` 是稳定且不含秘密的代码。`RecordedError` 不承诺无损保存原始 Go 错误链。

Replay 层的 `replay.RecordedCallError` 实现了 `agentscope.SemanticError` 与 `Is`，用于恢复 `Kind`/`Code` 及标准 Context 错误语义；它不能保证任意第三方 `errors.As` 的具体类型，也不能重现实际取消发生的时机。

## 已实现的 Recording 类型与方法

### Run 与错误

| 类型 | 字段或方法 | 说明 |
| --- | --- | --- |
| `RunStatus` | `RunRunning`、`RunSucceeded`、`RunFailed` | Agent 的逻辑运行状态。 |
| `RecordingStatus` | `RecordingPending`、`RecordingComplete`、`RecordingFailed` | 记录是否完整，与 Agent 运行状态独立。 |
| `Run` | `ID`、`AgentType`、`AgentVersion`、`Input`、`Config`、`StartedAt`、`FinishedAt` | 标识一次运行，并保存输入、配置快照和时间。 |
| `Run` | `Status`、`RecordingStatus`、`Output`、`Error`、`RecordingError` | 分别保存运行结果与录制结果；两类错误分开记录。 |
| `Run` | `LastSequence` | Recorder 维护的最后一条已写入事件的序号。MySQL 快照从 `runs.last_sequence` 读取该值。 |
| `RecordedError` | `Kind`、`Code`、`Message` | 可序列化的错误摘要；不保存原始 Go 错误链。 |
| `WriteError` | `Stage`、`Cause`；`Error()`、`Unwrap()`、`ErrorKind()`、`ErrorCode()` | 表示录制边界写入失败；保留原始错误供 `errors.Is/As` 检查，语义类别为 `recording`，代码为 `recording.<stage>`。 |
| `RecordError` | `RecordError(err error) *RecordedError` | 按 `WriteError`、Context、其他 `SemanticError`、普通错误的顺序生成记录摘要；`nil` 输入返回 `nil`。 |

### 事件与存储

```go
type Recorder interface {
    StartRun(context.Context, Run) error
    Append(context.Context, ExecutionEvent) error
    FinishRun(context.Context, string, *agentscope.Message, error) error
}
```

| 类型 | 字段或方法 | 说明 |
| --- | --- | --- |
| `EventKind` | `EventRunStarted`、`EventModelCallStarted`、`EventModelCallFinished`、`EventToolCallStarted`、`EventToolCallFinished`、`EventRunFinished` | 运行和调用边界的六种事件。 |
| `ExecutionEvent` | `RunID`、`Sequence`、`Kind`、`CallID`、`At` | 标识事件所属运行、顺序、类型、调用及发生时间；同一次调用的 Started/Finished 共用 `CallID`。 |
| `ExecutionEvent` | `ModelInput`、`ModelOutput`、`ToolName`、`ToolInput`、`ToolOutput`、`Output`、`Error` | 按事件类型保存模型请求/响应、工具参数/结果、运行输出或错误。 |
| `ExecutionEvent` | `Validate()` | 按 `Kind` 校验必需载荷、互斥字段、调用标识、非零 `Sequence`、时间和 JSON；工具的 Started 与 Finished 都要求 `ToolName`。 |
| `Recorder` | `StartRun(ctx, run)` | 建立运行记录并写入 `RunStarted`；内存实现拒绝重复或非法 Run ID、空白或带首尾空格的 `AgentType` / `AgentVersion`，以及非法配置 JSON。 |
| `Recorder` | `Append(ctx, event)` | 先确认录制状态仍为 `pending`，再检查 Context；由 Recorder 分配递增 `Sequence` 后调用 `Validate()`。追加失败时保留已有 `RecordingError`；必须先写入 Started 才能执行底层调用，Finished 使用同一 `CallID`。 |
| `Recorder` | `FinishRun(ctx, runID, output, runErr)` | 先在局部副本中计算状态、复制输出并验证 `RunFinished`，全部通过后才一起提交 Run 与事件；预提交失败不留下部分最终化状态，可重试。仅录制失败不写入 `Run.Error`；逻辑失败但记录完整时仍可标记 `RecordingComplete`。 |
| `InMemoryRecorder` | `StartRun`、`Append`、`FinishRun` | `Recorder` 的进程内实现，在内存中存储 Run 和事件；通过互斥锁保护 Run 和事件，为事件分配递增序号，并拒绝未配对或重复使用的 `CallID`。零值可直接使用。 |
| `InMemoryRecorder` | `Snapshot(ctx, runID) (Snapshot, error)` | 在锁内复制 Run 和有序事件，经 `Snapshot.Validate()` 校验后返回独立副本；不存在的 Run 包装 `ErrRunNotFound`，支持 Context 取消。 |

`Snapshot`、`RunSummary` 与统一的读取校验见第八层。`RunSummary` 是七字段的列表投影，不加载完整业务载荷。

`InMemoryRecorder` 只在当前进程内保存数据，存储位置在**内存**中，不保证崩溃恢复。对失败记录不提供恢复操作。调用事件缺少 Finished 或记录已失败时，`FinishRun` 将 `RecordingStatus` 标为 `failed` 并返回错误，避免上层将其当作完整记录。

### 调用装饰器与运行协调

| 类型或函数 | 方法 | 说明 |
| --- | --- | --- |
| `RecordingModel` | `NewRecordingModel(model, recorder, runID)` | 包装一个 `agentscope.Model`；要求非空依赖及无首尾空格的 Run ID。 |
| `RecordingModel` | `Generate(ctx, request)` | 先写 `ModelCallStarted`，再调用底层 Model，最后写 `ModelCallFinished`；Finished 写入成功后才交付响应或底层错误。 |
| `RecordingToolExecutor` | `NewRecordingToolExecutor(name, executor, recorder, runID)` | 包装一个工具执行器；拒绝空名称或首尾有空格的名称及 Run ID。每个已注册工具分别包装，再交给 `ToolRegistry`。 |
| `RecordingToolExecutor` | `Execute(ctx, arguments)` | 先写 `ToolCallStarted`，再执行工具，最后写 `ToolCallFinished`；Finished 写入失败时不交付工具结果。 |
| `RecordRun` | `RecordRun(ctx, recorder, run, execute)` | 在 `execute` 前调用 `StartRun`，执行后调用 `FinishRun`；RunFinished 写入失败时隐藏成功输出并返回 `WriteError`。 |

装饰器为每次调用生成 `CallID`，并记录开始和结束时间。底层调用返回或 `execute` 结束后，即使原 Context 已取消，也通过 `finalizeContext`（基于 `context.WithoutCancel(ctx)` 并附加 `10s` 独立超时 `defaultFinalizeTimeout`）尝试写入 `Finished` 或 `FinishRun`，防止数据库无响应时无限阻塞。`Started` 写失败则不执行底层调用；`Finished` 写失败则不向 Agent 交付结果。若底层调用与录制同时失败，用 `errors.Join` 保留两个错误，Model、工具和 `RecordRun` 均遵守此规则。调用已产生的外部副作用不会被撤销。

## 包位置与当前阶段

当前文件位置如下：

```text
agentscope/errors.go
recording/run.go
recording/error.go
recording/event.go
recording/recorder.go
recording/memory.go
recording/snapshot.go
recording/model.go
recording/tool.go
replay/（见第六层）
```

Task 1.1-A 原定的错误与 Run 类型，以及后续的事件存储和调用装饰器均已实现。Recording 测试使用 fake Model 和 fake Tool。

# 第五层：持久化存储层（`internal/storage/mysql/` & `migrations/`）

MySQL Recorder 位于 `internal/storage/mysql`，沿用上文的 `Recorder`、`Run` 和 `ExecutionEvent` 契约。`NewRecorder(*sql.DB)` 接收由调用方管理的连接池，`Snapshot(ctx, runID)` 在同一数据库快照内按序读取 Run 和事件，并校验首尾边界、序号、载荷和调用配对。完整录制必须有成对的调用事件。未完成或失败的录制保留原来的状态，供人工检查。

## Run 与事件的存储

MySQL 将 Run 元数据和执行事件分别存入 `runs`、`execution_events`。`runs` 保存 Run 的状态及结果；`execution_events` 保存同一 Run 中按 `sequence` 排序的执行事实。事件采用 append-only：写入后不更新、覆盖或删除既有事件来修正历史。

`execution_events` 的公共字段使用关系型列，包括 `event_id`、`run_id`、`sequence`、`kind`、`call_id` 和 `at`。模型请求与响应、工具参数与结果、运行输出或错误等事件特有 Payload 使用 MySQL JSON 列保存。公共字段可直接用于关联、排序及约束；JSON 保存不同事件类型的内容，不要求为每种事件另建一张表。

写入时同时保存序列化后的 `payload_bytes`，读取和重试核实使用这些字节，避免 MySQL 的 JSON 规范化改变原始数字等内容。时间统一保存为 UTC，精度为微秒。追加和最终化使用 Run 行锁串行分配 `sequence`。

两项唯一约束承担不同职责：

```sql
UNIQUE KEY uq_event_id (event_id),
UNIQUE KEY uq_run_sequence (run_id, sequence)
```

`event_id` 标识一次逻辑事件写入；`(run_id, sequence)` 保证同一个 Run 的顺序位置只有一条事件。两者均不能代替对事件内容的核实。

### 写入与事务边界

`Append` 写入的事件逐条独立提交，不为整个 Run 保持长事务。`Started` 事件必须确认写入后才执行底层 Model 或工具；`Finished` 事件必须确认写入后才向 Agent 交付结果。这与上文的 fail-closed 行为一致。

Run 最终化是例外：`FinishRun` 在一个短事务中同时更新 `runs` 的最终状态并写入 `RunFinished`。两项操作一起提交或一起回滚，避免最终状态与结束事件不一致。若无法确认最终化已成功，不能把该 Run 作为完整录制交付 Replay；存储中的状态也不能仅凭调用方收到的错误推断。

### 单次调用内部重试与提交确认

当前采用方案 A：MySQL Recorder 只在**同一次调用（`StartRun`、`Append`、`FinishRun`）内部**处理网络错误重试。每次调用在首次写入前确定 `event_id`、`sequence`，并将要写入的事件数据序列化固定。后续重试复用同一组值，不重新生成 ID、分配序号或序列化事件。

网络错误可能发生在 MySQL 已提交、但确认响应尚未到达 Recorder 时。此时不能只根据网络错误断言写入失败。重新连通数据库后，需要通过 `verifyEvent` 核实既有记录；若重试次数耗尽或仍无法核实结果，返回包含 `ErrUnconfirmed` 的错误，不把结果不确定的写入当作成功。

### 唯一键冲突与幂等性

发生唯一键冲突时，读取既有事件并比较 `event_id`、`run_id`、`sequence` 及完整事件内容。只有确认它与本次固定的写入数据完全一致，才能认定为同一次写入已经成功。冲突处理不能只看 MySQL 的 Duplicate Key 错误，也不能覆盖原事件。

| 情况 | 处理 |
| --- | --- |
| 两项唯一约束均无冲突 | 插入新事件。 |
| `event_id` 相同，序号及完整内容也相同 | 认定本次逻辑事件已经写入。 |
| `event_id` 相同，但 `sequence` 或其他事件内容不同 | 返回幂等冲突。 |
| `event_id` 不同，但 `(run_id, sequence)` 相同 | 返回顺序位置冲突。 |
| 提交结果不确定，且暂时无法读取核实 | 保留不确定性并返回错误，不报告成功。 |

### 当前范围与后续扩展

方案 A 不支持跨 `Append` 调用重试。一次调用返回错误后，调用方再次调用 `Append`，不能保证复用此前的 `event_id`，因此不能把它视为对原逻辑事件的安全重试。当前不为此修改 `ExecutionEvent` 或 `Recorder` 公开接口。

未来确需跨调用重试时，需要让多次调用共享稳定的 `event_id` 和原始 `sequence`，再决定由事件类型还是 Recorder 接口承载该契约。跨进程恢复还需要有持久化来源保存原事件及其标识，不属于当前设计范围。

### 运行与验证

1. 准备 MySQL 8.0 数据库并在环境变量或项目根目录 `.env` 中设置 `AGENTSCOPE_MYSQL_DSN`，格式如 `user:password@tcp(127.0.0.1:3306)/agentscope`。
2. 从项目根目录运行 `go run ./cmd/demo`（默认 `-mode=record`）时会自动调用 `mysql.MigrateUp`（基于 `golang-migrate` 与内嵌 `migrations/*.up.sql`），通过 `schema_migrations` 表管理版本并应用未执行的迁移；回滚可使用 `mysql.MigrateDown` 执行对应的 `*.down.sql`。录制结束输出 `Run ID`（即使 Agent 运行失败，只要已建档也会输出 `Run ID`），随后可通过 `go run ./cmd/demo -mode=replay -run-id=<RunID>` 只读读取并严格重放。

MySQL 集成测试使用 `AGENTSCOPE_MYSQL_TEST_DSN` 指向一个空的测试数据库。执行 `go test -count=1 ./internal/storage/mysql` 可验证版本化迁移（含幂等与回滚）、持久化读取、写入确认丢失、冲突和最终化回滚。


## 已实现的 MySQL 持久化类型与方法

### 错误哨兵

```go
var (
    ErrEventConflict    = errors.New("event ID already exists with different content")
    ErrSequenceConflict = errors.New("event sequence is occupied by another event")
    ErrUnconfirmed      = errors.New("event write could not be confirmed")
)
```

三个包级错误用于区分唯一键冲突的具体原因。调用方可用 `errors.Is` 识别：

| 错误 | 触发条件 |
| --- | --- |
| `ErrEventConflict` | 数据库中已存在相同 `event_id`，但 `sequence` 或载荷内容与当前写入不一致。 |
| `ErrSequenceConflict` | `(run_id, sequence)` 位置已被另一个 `event_id` 占据。 |
| `ErrUnconfirmed` | 写入结果不确定（如网络错误发生在 MySQL 已提交但确认未到达时），且重试后仍无法核实。 |

### Recorder

```go
type Recorder struct {
    db *sql.DB
}

func NewRecorder(db *sql.DB) (*Recorder, error)
```

`Recorder` 是 `recording.Recorder` 接口的 MySQL 实现。`NewRecorder` 接收由调用方管理的连接池（不为 `nil`），Recorder 自身不创建或关闭连接池。连接池对应的数据库须已应用 `migrations` 中的版本化迁移（可由 `MigrateUp` 自动执行）。

编译期接口检查：

```go
var _ recording.Recorder = (*Recorder)(nil)
```

### 内部载荷序列化

```go
type eventPayload struct {
    ModelInput  *agentscope.ModelRequest  `json:"model_input,omitempty"`
    ModelOutput *agentscope.ModelResponse `json:"model_output,omitempty"`
    ToolName    string                    `json:"tool_name,omitempty"`
    ToolInput   json.RawMessage           `json:"tool_input,omitempty"`
    ToolOutput  json.RawMessage           `json:"tool_output,omitempty"`
    Output      *agentscope.Message       `json:"output,omitempty"`
    Error       *recording.RecordedError  `json:"error,omitempty"`
}
```

`eventPayload` 是 `ExecutionEvent` 中按事件类型变化的载荷子集，用于序列化为 `payload`（JSON 列）和 `payload_bytes`（LONGBLOB 列）。公共字段（`event_id`、`run_id`、`sequence`、`kind`、`call_id`、`at`）使用关系型列，不进入载荷 JSON。

### 内部存储事件

```go
type storedEvent struct {
    id       [16]byte            // 随机生成的 16 字节事件唯一标识（对应 BINARY(16)）
    runID    string              // 所属 Run 的标识
    sequence uint64              // 同一 Run 内单调递增的事件序号
    kind     recording.EventKind // 事件类型（如 model_call_started）
    callID   sql.NullString      // 调用边界事件共享的调用 ID（Run 边界事件为 NULL）
    at       string              // UTC 微秒精度时间字符串（DATETIME(6)）
    payload  string              // 事件的内部载荷 JSON 字符串（同步写入 payload 与 payload_bytes）
}
```

`storedEvent` 是写入 MySQL 前的固化表示。`id` 由 `crypto/rand` 生成 16 字节随机值（对应 `BINARY(16)`），`at` 格式为 `2006-01-02 15:04:05.000000`（UTC 微秒精度），`payload` 是 `eventPayload` 的 JSON 字符串。同一次 `Append` 调用内的重试复用同一份 `storedEvent`，不重新生成 ID、分配序号或序列化载荷。

#### packEvent

```go
func packEvent(event recording.ExecutionEvent) (*storedEvent, error)
```

将 `ExecutionEvent` 转换为 `storedEvent`。处理步骤：

1. 调用 `event.Validate()` 校验必需载荷与互斥字段。
2. 检查 `CallID` 长度不超过 255 字节（对应 `VARBINARY(255)`）。
3. 将载荷子集序列化为 JSON。
4. 由 `crypto/rand` 生成 16 字节 `event_id`。
5. 将时间截断为 UTC 微秒精度并格式化。

#### storedEvent.insert

```go
func (e *storedEvent) insert(ctx context.Context, tx *sql.Tx) error
```

在已有事务中执行 `INSERT INTO execution_events`，同时写入 `payload`（JSON 列）和 `payload_bytes`（LONGBLOB 列，内容为同一份 JSON 字节）。不创建或提交事务；事务管理由调用方负责。

### Recorder 方法

| 方法 | 签名 | 说明 |
| --- | --- | --- |
| `StartRun` | `(ctx, run) error` | 预先固化 `StartedAt` 与 `run_started` 事件，通过 `writeConfirmed` 在单事务中插入 `runs` 行（状态 `running`/`pending`，`last_sequence = 1`）和 `run_started` 事件。校验 Run ID 长度 ≤ 255、AgentType/AgentVersion 非空且无首尾空格、Config 合法 JSON；零值 `StartedAt` 使用当前时间。 |
| `Append` | `(ctx, event) error` | 通过 `writeConfirmed` 写入一条调用边界事件；最终失败后调用 `markFailed`。 |
| `FinishRun` | `(ctx, runID, output, runErr) error` | 通过 `writeConfirmed` 在单事务中加锁读取 Run、查询未闭合调用、固化 `FinalizeRun` 终态与 `run_finished` 事件并提交。失败时不调用 `markFailed`；确认提交后若 `RecordingStatus == RecordingFailed`，仍返回 `WriteError{Stage: "incomplete"}`。 |
| `Snapshot` | `(ctx, runID) (Run, []ExecutionEvent, error)` | 在只读 `REPEATABLE READ` 事务中按序读取 Run 和全部事件，校验后返回独立副本。 |

#### 共享确认重试流程（`writeConfirmed`）

```go
func (r *Recorder) writeConfirmed(ctx context.Context, attempt func() (*storedEvent, error)) error
```

`StartRun`、`Append` 和 `FinishRun` 共用 `writeConfirmed` 执行最多 3 次写入尝试与提交确认：

```text
writeConfirmed(ctx, attempt)
    ├─ 最多 3 次循环
    │   ├─ fixed, err := attempt()   // startOnce / appendOnce / finishOnce
    │   ├─ 成功 → 返回 nil
    │   ├─ fixed != nil 且 (网络错误 / 唯一键冲突 / ErrSequenceConflict)
    │   │   └─ verifyEvent(ctx, fixed)
    │   │       ├─ 找到且完全一致 → 返回 nil（确认已提交）
    │   │       ├─ ErrEventConflict / ErrSequenceConflict → 中止并返回冲突错误
    │   │       └─ 未找到或核实出错 → 累积 ErrUnconfirmed，网络错误时继续重试
    │   └─ 非网络错误或 Context 已取消 → 中止
    └─ 返回错误（Append 额外调用 markFailed）
```

#### startOnce / appendOnce / finishOnce

```go
func (r *Recorder) startOnce(ctx context.Context, run recording.Run, config any, event *storedEvent) error
func (r *Recorder) appendOnce(ctx context.Context, event recording.ExecutionEvent, fixed **storedEvent) error
func (r *Recorder) finishOnce(ctx context.Context, runID string, output *agentscope.Message, runErr error, next *recording.Run, fixed **storedEvent, values *[]any) error
func encodeRunResults(run recording.Run) ([]any, error)
```

| 函数 | 说明 |
| --- | --- |
| `startOnce` | 单事务插入 `runs` 与预先固化的 `run_started` 事件并提交。 |
| `appendOnce` | 通过 `SELECT ... FOR UPDATE` 加锁 `runs` 行；首次调用分配 `sequence = last_sequence + 1`、`packEvent` 固化 `*fixed` 并调用 `validateCall`；重试时校验 `sequence` 仍为 `last_sequence + 1`（否则返回 `ErrSequenceConflict`）。写入后更新 `runs.last_sequence`。 |
| `finishOnce` | 通过 `SELECT ... FOR UPDATE` 加锁 `runs` 行；若 `FinishedAt != nil`，首次尝试返回 `"run already finished"`，重试时返回 `ErrSequenceConflict` 以触发 `verifyEvent` 核实是否由本次调用提交。首次尝试查询未闭合调用、执行 `FinalizeRun`、`packEvent` 与 `encodeRunResults` 并固化状态；重试时校验 `(*fixed).sequence == run.LastSequence + 1`。同事务更新 `runs` 并插入 `run_finished`。 |
| `encodeRunResults` | 将 `Run.Output`、`Run.Error`、`Run.RecordingError` 编码为可空 JSON 字符串列参数。 |

#### validateCall

```go
func validateCall(ctx context.Context, tx *sql.Tx, event recording.ExecutionEvent) error
```

在事务内查询同一 `run_id` 和 `call_id` 的最近一条事件，校验调用配对：

- **Started 事件**：同 `call_id` 不能已存在（防止重用已完成的 CallID）。
- **Finished 事件**：同 `call_id` 必须有匹配的 Started（模型调用对模型调用，工具调用对同名工具调用），通过 `matchesStart` 判断。

```go
func isCallStart(kind recording.EventKind) bool
func matchesStart(kind recording.EventKind, toolName string, finished recording.ExecutionEvent) bool
```

#### verifyEvent

```go
func (r *Recorder) verifyEvent(ctx context.Context, event *storedEvent) (bool, error)
```

在写入结果不确定时核实数据库中是否已存在该事件。通过单条查询同时按 `event_id` 和 `(run_id, sequence)` 检索，比对全部公共字段、`payload` 和 `payload_bytes`：

- **找到且完全一致**：返回 `(true, nil)`，认定本次逻辑事件已经写入。
- **`event_id` 不同但序号位置相同**：返回 `ErrSequenceConflict`。
- **`event_id` 相同但内容不同**：返回 `ErrEventConflict`。
- **未找到或查询失败**：返回 `(false, err)`，保留不确定性。

#### markFailed

```go
func (r *Recorder) markFailed(ctx context.Context, runID string, cause error) error
```

在 `Append` 最终失败后，使用独立的带 2 秒超时的 Context（`context.WithoutCancel` + `context.WithTimeout`），尝试将 `runs.recording_status` 更新为 `failed`。仅在 `recording_status = 'pending'` 且 `finished_at IS NULL` 时生效；`recording_error` 使用 `COALESCE` 保留既有错误，不覆盖先前记录的失败原因。

#### Snapshot 读取与校验

```go
func (r *Recorder) Snapshot(ctx context.Context, runID string) (recording.Snapshot, error)
```

在只读 `REPEATABLE READ` 隔离级别事务中按序读取 Run 和全部事件。内部调用 `readRun`（不加行锁）和 `readEvents`，检查 `LastSequence` 与行数一致，再通过 `recording.Snapshot.Validate()` 校验 Run/Event 结构和调用配对；提交成功后返回快照。不存在的 Run 包装 `recording.ErrRunNotFound`。

```go
func readEvents(ctx context.Context, tx *sql.Tx, runID string) ([]recording.ExecutionEvent, error)
```

按 `sequence` 升序读取 `execution_events`。每条事件同时比对 `payload` 与 `payload_bytes`（通过 `payload = CAST(CONVERT(payload_bytes USING utf8mb4) AS JSON)` 在数据库端比较）；不一致时返回错误。事件载荷从 `payload_bytes` 解码为 `eventPayload`，再映射回 `ExecutionEvent` 的各载荷字段。

```go
func (s Snapshot) Validate() error // 位于 recording/snapshot.go
```

校验快照的完整性与一致性：

| 校验项 | 规则 |
| --- | --- |
| 事件数量 | `uint64(len(events)) == run.LastSequence`，且非空。 |
| 首事件 | 必须为 `run_started`，时间与 `run.StartedAt` 一致。 |
| 未完成 Run | `Status` 为 `running`；末尾事件不是 `run_finished`；`RecordingStatus` 不为 `complete`。 |
| 已完成 Run | `Status` 不为 `running`；`RecordingStatus` 不为 `pending`；末尾事件为 `run_finished` 且时间与 `run.FinishedAt` 一致；末尾事件的 `Output` 和 `Error` 与 Run 快照一致。 |
| 序号连续 | 每条事件的 `Sequence == i + 1` 且 `RunID == run.ID`。 |
| 事件载荷 | 每条事件通过 `Validate()` 校验。 |
| 调用配对 | `run_started` 只能在首位；`run_finished` 只能在末位；Started/Finished 通过 `matchesStart` 配对；不允许重用 `CallID`。 |
| 完整录制 | `RecordingComplete` 时不允许有未闭合的调用（`pending == 0`）。 |

未完成或失败的录制保留原始状态返回，供人工检查；但完整性校验不通过时返回错误。

### 网络错误与唯一键冲突判定

```go
func isNetworkError(err error) bool
func duplicateKey(err error) bool
```

| 函数 | 判定逻辑 |
| --- | --- |
| `isNetworkError` | 排除 `context.Canceled` 和 `context.DeadlineExceeded`；匹配 `net.Error`、`driver.ErrBadConn`、`mysqldriver.ErrInvalidConn`、`io.EOF`、`io.ErrUnexpectedEOF`。这些错误的共性是写入结果不确定，需要核实。 |
| `duplicateKey` | 检查 `mysqldriver.MySQLError` 且错误号为 `1062`（`ER_DUP_ENTRY`）。 |

### readRun

```go
func readRun(ctx context.Context, tx *sql.Tx, id string, lock bool) (recording.Run, error)
```

在事务内读取 `runs` 表中指定 ID 的记录，将 `last_sequence` 填入 `Run.LastSequence`。`lock` 为 `true` 时追加 `FOR UPDATE` 加行锁（用于 `FinishRun`），为 `false` 时普通读取（用于 `Snapshot`）。JSON 列（`output`、`run_error`、`recording_error`）逐项解码；`config` 保持为 `json.RawMessage`。时间列通过 `CAST(... AS CHAR)` 读取后解析，避免 MySQL 驱动的时区转换。

### 时间与名称辅助

```go
const timestampLayout = "2006-01-02 15:04:05.000000"

func storageTime(at time.Time) time.Time
func validName(name string) bool
```

| 函数 | 说明 |
| --- | --- |
| `storageTime` | 转为 UTC 并截断到微秒精度，匹配 MySQL `DATETIME(6)` 的存储精度。 |
| `validName` | 非空且无首尾空格。与 `recording` 包中同名函数行为一致。 |

### 包位置

```text
internal/storage/mysql/run_store.go     — Recorder 结构、StartRun/startOnce、FinishRun/finishOnce、encodeRunResults、readRun
internal/storage/mysql/event_store.go   — Append、writeConfirmed、appendOnce、verifyEvent、markFailed、packEvent、错误哨兵
internal/storage/mysql/snapshot.go      — Snapshot、readEvents；领域一致性校验由 recording.Snapshot.Validate 承担
internal/storage/mysql/list_runs.go     — ListRuns、摘要查询与游标分页
internal/storage/mysql/migrate.go       — 基于 golang-migrate 的 MigrateUp、MigrateDown（iofs + mysql）
internal/storage/mysql/migrate_test.go  — 内嵌迁移源校验与 DSN 前置检查单元测试
internal/storage/mysql/recorder_test.go — 集成测试（需要 AGENTSCOPE_MYSQL_TEST_DSN）
migrations/migrations.go                — //go:embed *.sql
migrations/001_recording.up.sql         — 001 正向建表迁移
migrations/001_recording.down.sql       — 001 回滚删表迁移
migrations/002_run_query.up.sql          — 002 增加 Run 列表索引
migrations/002_run_query.down.sql        — 002 删除 Run 列表索引
```

# 第六层：Replay 重放层（`replay/`）

> **当前实现范围**：Replay 包已提供会话、匹配、运行协调、模型与工具适配器、Tripwire 及文件快照入口。M1 装配规则见 [M1设计草案.md](./M1设计草案.md)，M2 文件契约见 [M2设计草案.md](./M2设计草案.md)。

### 错误模型（`replay/error.go`）

```go
type ReplayErrorKind string

const (
    ErrKindInvalidRecording ReplayErrorKind = "invalid_recording"
    ErrKindInputMismatch    ReplayErrorKind = "input_mismatch"
    ErrKindConfigMismatch   ReplayErrorKind = "config_mismatch"
    ErrKindRequestMismatch  ReplayErrorKind = "request_mismatch"
    ErrKindUnexpectedCall   ReplayErrorKind = "unexpected_call"
    ErrKindUnconsumedEvents ReplayErrorKind = "unconsumed_events"
    ErrKindResultMismatch   ReplayErrorKind = "result_mismatch"
    ErrKindTripwire         ReplayErrorKind = "tripwire_triggered"
)

type ReplayError struct {
    Kind     ReplayErrorKind // 重放失败分类（如 request_mismatch、unconsumed_events）
    RunID    string          // 关联的 Run 标识
    Sequence uint64          // 发生偏离或失败的事件序号（0 表示非事件位置错误）
    Message  string          // 简明的诊断描述
    Mismatch *Mismatch       // 请求或输出偏离时的安全差异摘要（可选）
    Cause    error           // 触发本次重放失败的底层错误（可选）
}

func (e *ReplayError) Error() string
func (e *ReplayError) Unwrap() error

type RecordedCallError struct {
    Recorded recording.RecordedError // 历史 Finished 事件中记录的结构化错误摘要
}

var _ agentscope.SemanticError = (*RecordedCallError)(nil)

func NewRecordedCallError(rec recording.RecordedError) *RecordedCallError
func (e *RecordedCallError) Error() string
func (e *RecordedCallError) ErrorKind() agentscope.ErrorKind
func (e *RecordedCallError) ErrorCode() string
func (e *RecordedCallError) Is(target error) bool
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `ReplayError.Error` | 格式化输出 `Kind`、非零 `Sequence`、`Message` 以及（如有）`Mismatch` 的字段路径与安全摘要。 |
| `ReplayError.Unwrap` | 返回内部 `Cause`，保留底层存储或校验错误供 `errors.Is`/`errors.As` 检查。 |
| `NewRecordedCallError` | 将 `recording.RecordedError` 包装为 `*RecordedCallError`。 |
| `RecordedCallError.Error` | 返回记录的诊断 `Message`，为空时返回 `"recorded call failed"`。 |
| `RecordedCallError.ErrorKind` / `ErrorCode` | 实现 `agentscope.SemanticError`，分别返回 `Recorded.Kind` 与 `Recorded.Code`。 |
| `RecordedCallError.Is` | 当 `Recorded.Kind == ErrorKindCanceled` 时匹配 `context.Canceled`，当 `ErrorKindTimeout` 时匹配 `context.DeadlineExceeded`。 |

- **设计原因**：
  - **双层错误隔离**：`ReplayError` 表示重放基础设施或契约失败（如录制损坏、请求偏离、记录未耗尽），携带 `RunID`、`Sequence` 与 `Mismatch` 以便精确定位首个偏离点；`RecordedCallError` 则用于向被重放的 Agent 忠实返回历史调用错误。
  - **语义恢复而非类型还原**：`RecordedCallError` 实现 `agentscope.SemanticError` 保留 `Kind`/`Code`，并通过 `Is` 恢复 `context.Canceled`（对应 `ErrorKindCanceled`）和 `context.DeadlineExceeded`（对应 `ErrorKindTimeout`），不依赖第三方具体 Go 错误类型（如 `*deepseek.APIError`）。

### 会话与事件游标（`replay/session.go`）

```go
type SnapshotReader interface {
    Snapshot(ctx context.Context, runID string) (recording.Snapshot, error)
}

type Session struct {
    run    recording.Run              // 经深拷贝的完整录制 Run 元数据
    events []recording.ExecutionEvent // 按 Sequence 升序排列的事件切片副本
    cursor int                        // 指向下一条待消费事件的游标索引
}

func OpenSession(ctx context.Context, reader SnapshotReader, runID string) (*Session, error)
func NewSession(run recording.Run, events []recording.ExecutionEvent) (*Session, error)
func (s *Session) Run() recording.Run
func (s *Session) NextEvent() (recording.ExecutionEvent, error)
func (s *Session) NextCallFinished(callID string) (recording.ExecutionEvent, error)
func (s *Session) ConsumeCall(callID string) error
func (s *Session) ConsumeRunStarted() error
func (s *Session) ConsumeRunFinished() error
func (s *Session) VerifyExhausted() error
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `OpenSession` | 校验 `ctx`、`reader` 与非空无首尾空格 `runID`，检查 `ctx.Err()` 后调用 `reader.Snapshot(ctx, runID)`；识别读取层的 `ErrInvalidRecording`，确认返回的 `snapshot.Run.ID == runID` 并交由 `NewSession(snapshot.Run, snapshot.Events)` 构造。 |
| `NewSession` | 纯内存校验并构造会话：检查 `RecordingComplete`、`RecordingError == nil`、首尾边界事件（`EventRunStarted`/`EventRunFinished` 时间与结果一致）、`Sequence == i+1`、每条事件 `Validate()`、相邻 `Started`/`Finished` 配对与 `CallID` 去重，随后深拷贝 `Run` 与全部事件载荷。 |
| `Run` | 返回 `s.run` 的深拷贝副本，防止外部修改会话元数据。 |
| `NextEvent` | 只读返回 `events[cursor]` 的深拷贝副本，不推进游标；游标已耗尽时返回 `ErrKindUnexpectedCall`。 |
| `NextCallFinished` | 校验当前游标处为 `callID` 对应的 `Started` 事件且下一条为配对的 `Finished` 事件，只读返回 `Finished` 副本，不推进游标。 |
| `ConsumeCall` | 调用内部校验确认 `callID` 与当前游标处的 `Started`/`Finished` 事件对匹配后，将 `cursor` 推进 `2`。 |
| `ConsumeRunStarted` | 确认 `cursor == 0` 且当前事件为 `EventRunStarted`，将 `cursor` 推进 `1`。 |
| `ConsumeRunFinished` | 确认当前事件为 `EventRunFinished`（若不是则转交 `VerifyExhausted` 报告剩余事件），将 `cursor` 推进 `1`。 |
| `VerifyExhausted` | 检查 `cursor == len(events)`；若有未消费事件，返回 `ErrKindUnconsumedEvents`，指明剩余数量与下一条事件的 `Sequence` 和 `Kind`。 |

- **核心行为**：
  - `OpenSession` 检查 `ctx`、`reader` 与 `runID` 后调用 `reader.Snapshot`，并确认返回的 `snapshot.Run.ID == runID` 后交由 `NewSession` 构造。
  - `NewSession` 独立校验 `RecordingComplete`、`RecordingError == nil`、首尾边界（`EventRunStarted`/`EventRunFinished` 时间与结果）、`Sequence` 连续性、每条事件的 `Validate()`、中间调用的相邻 `Started`/`Finished` 配对与 `CallID` 去重，并通过 `cloneRun` / `cloneEvent` 深拷贝全部可变载荷。
  - `NextEvent()` 与 `NextCallFinished(callID)` 只读返回事件副本而不推进游标；`ConsumeCall(callID)` 在校验匹配后将 `cursor` 推进 2；`ConsumeRunStarted()` / `ConsumeRunFinished()` 分别消费首尾边界事件；`VerifyExhausted()` 确认 `cursor == len(events)`。
- **关键设计原因**：
  - **保留原始事件序列而非折叠为 Call**：使 `run_started`、`run_finished` 与模型/工具调用事件遵循统一的游标消费语义，避免漏检边界事件。
  - **探测与消费分离**：`NextEvent` 只读不推进，确保请求匹配失败时游标停在首个偏离点，`VerifyExhausted` 也能准确报告剩余事件位置。
  - **M1 单流简化**：不预设 `sync.Mutex` 或 `firstErr` 状态，由 `ReplayRun` 负责保留首个偏离错误。

### 请求匹配与安全摘要（`replay/matcher.go`）

```go
type Mismatch struct {
    RunID    string // 关联的 Run 标识
    Sequence uint64 // 偏离发生的预期事件序号
    CallKind string // 调用类型（"model" 或 "tool"）
    Field    string // 首个偏离字段路径（如 "messages[1].content"、"arguments"）
    Expected string // 脱敏后的预期值摘要（仅长度/类型/元素数）
    Actual   string // 脱敏后的实际值摘要（仅长度/类型/元素数）
}

func MatchModelRequest(runID string, sequence uint64, expected, actual agentscope.ModelRequest) *Mismatch
func MatchToolCall(runID string, sequence uint64, expectedName string, expectedArgs json.RawMessage, actualName string, actualArgs json.RawMessage) *Mismatch
```

| 函数 | 职责与实现说明 |
| --- | --- |
| `MatchModelRequest` | 按 `Model` → `Parameters`（`Temperature`/`TopP`/`MaxTokens`/`ToolChoice`）→ `Tools`（`Name`/`Description`/`Parameters`）→ `Messages`（`Role`/`Content`/`ToolCallID`/`ToolCalls`）顺序逐项比对，发现首个差异时填充 `RunID`、`Sequence`、`CallKind: "model"` 并返回 `*Mismatch`。 |
| `MatchToolCall` | 先比对 `ToolName`，再以 JSON 语义比较 `Arguments`，发现差异时填充 `RunID`、`Sequence`、`CallKind: "tool"` 并返回 `*Mismatch`。 |
| `decodeJSON` / `matchJSON` | 对可选 JSON 字段区分未设置与非法 JSON；通过 `json.NewDecoder` + `UseNumber()` 解码后用 `reflect.DeepEqual` 比较语义相等，并生成仅含根类型/字段数/元素数的安全摘要。 |

- **核心行为**：
  - `MatchModelRequest` 按 `Model` → `Parameters`（`Temperature`、`TopP`、`MaxTokens`、`ToolChoice`）→ `Tools`（`Name`、`Description`、`Parameters`）→ `Messages`（`Role`、`Content`、`ToolCallID`、`ToolCalls`）顺序逐项比对，返回首个差异。
  - `MatchToolCall` 先比对 `ToolName`，再比对 `Arguments`。
- **关键设计原因**：
  - **JSON 语义比较（`UseNumber`）**：`decodeJSON` 使用 `json.NewDecoder` 开启 `UseNumber()` 解析后以 `reflect.DeepEqual` 比较，既忽略对象键序与空白差异，又保留数字原文精度（区分 `1` 与 `1.0` 且不因浮点转换丢失大整数精度）。
  - **安全脱敏摘要**：`stringSummary` 与 `decodeJSON` 仅生成字符串字节长度、JSON 字段数/元素数或根类型等摘要，不在 `Mismatch.Expected`/`Actual` 中暴露原始文本、JSON 键名或载荷值，防止敏感信息进入错误输出。

### 模型与工具适配器（`replay/model.go` & `replay/tool.go`）

```go
type ReplayModel struct {
    session *Session // 共享的重放会话与事件游标
}

var _ agentscope.Model = (*ReplayModel)(nil)

func NewReplayModel(session *Session) (*ReplayModel, error)
func (m *ReplayModel) Generate(ctx context.Context, request agentscope.ModelRequest) (agentscope.ModelResponse, error)

type ReplayToolExecutor struct {
    name    string   // 当前适配器绑定的工具名（非空且无首尾空格）
    session *Session // 共享的重放会话与事件游标
}

var _ agentscope.ToolExecutor = (*ReplayToolExecutor)(nil)

func NewReplayToolExecutor(name string, session *Session) (*ReplayToolExecutor, error)
func (t *ReplayToolExecutor) Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error)
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `NewReplayModel` | 校验 `session != nil` 并返回实现 `agentscope.Model` 的 `*ReplayModel`（为空时返回 `ErrKindInvalidRecording`）。 |
| `ReplayModel.Generate` | 检查 `m != nil`，通过 `session.nextCallStarted(ctx, EventModelCallStarted)` 探测下一条预期模型开始事件；调用 `MatchModelRequest` 比对请求（不匹配时直接返回 `*ReplayError` 且不推进游标）；匹配后通过 `session.consumeCallResult(ctx, started.CallID)` 消费事件对并返还 `*finished.ModelOutput` 或 `*RecordedCallError`。 |
| `NewReplayToolExecutor` | 校验 `session != nil` 且 `name` 非空无首尾空格，返回实现 `agentscope.ToolExecutor` 的 `*ReplayToolExecutor`。 |
| `ReplayToolExecutor.Execute` | 检查 `t != nil`，通过 `session.nextCallStarted(ctx, EventToolCallStarted)` 探测下一条预期工具开始事件；调用 `MatchToolCall` 比对 `ToolName` 与 `Arguments`；匹配后通过 `session.consumeCallResult(ctx, started.CallID)` 消费事件对并返回 `finished.ToolOutput` 或 `*RecordedCallError`。 |

- **关键设计原因**：
  - **共用内部探测与消费流程**：`ReplayModel` 与 `ReplayToolExecutor` 共同复用 `Session` 内部的 `nextCallStarted`（校验 `session`/`ctx`、检查预期事件类型并区分 `call_kind` 不匹配与游标耗尽）和 `consumeCallResult`（读取 `Finished` 副本、推进游标并还原 `RecordedCallError`），避免在两个适配器中重复相同的游标与错误边界逻辑。
  - **偏离不推进游标**：`MatchModelRequest` / `MatchToolCall` 在 `consumeCallResult` 之前执行，确保请求偏离时游标停留在首个出错事件，便于后续定位。

### 生命周期协调（`replay/runner.go`）

```go
type ReplayResult struct {
    Output   agentscope.Message // 重放得到的 Agent 最终输出消息
    AgentErr error              // 被重放的 Agent 业务/执行错误（历史 RunFailed 时非 nil）
}

type ConfigComparer func(recordedConfig json.RawMessage) error

func ReplayRun(
    ctx context.Context,
    session *Session,
    input string,
    compareConfig ConfigComparer,
    execute func(context.Context) (agentscope.Message, error),
) (ReplayResult, error)
```

| 函数 | 职责与实现说明 |
| --- | --- |
| `ReplayRun` | 负责一次重放的完整生命周期：校验参数与 `ctx.Err()` → 比对 `input` 与 `compareConfig` → `ConsumeRunStarted()` → 执行 `execute(ctx)` → 若返回 `*ReplayError` 则立即透传首个偏离 → `verifyOutcome` → `ConsumeRunFinished()` 与 `VerifyExhausted()` → 返回 `ReplayResult` 与 `nil`。 |
| `verifyOutcome` | 按历史 `Run.Status` 校验最终结果：`RunSucceeded` 要求 `agentErr == nil` 且 `output` 与 `*run.Output` 语义一致；`RunFailed` 要求 `recording.RecordError(agentErr)` 的 `Kind` 与 `Code` 与 `run.Error` 一致。 |

- **核心行为**：
  1. 校验 `ctx`、`session`、`execute` 与 `ctx.Err()`。
  2. 比对 `input == run.Input`，并调用 `compareConfig(run.Config)` 校验配置语义一致性（不允许 `compareConfig` 为 `nil`）。
  3. 调用 `session.ConsumeRunStarted()` 后执行 `execute(ctx)`。
  4. 若 `agentErr` 可通过 `errors.As` 解出 `*ReplayError`，直接返回该首个偏离错误。
  5. 调用 `verifyOutcome` 比对最终结果（`RunSucceeded` 比对 `Output`；`RunFailed` 通过 `recording.RecordError(agentErr)` 比对 `Kind` 与 `Code`）。
  6. 调用 `session.ConsumeRunFinished()` 与 `session.VerifyExhausted()`，全部通过后返回 `ReplayResult{Output: output, AgentErr: agentErr}, nil`。
- **关键设计原因**：
  - **保留首个偏离**：`execute` 返回 `*ReplayError` 时立即短路返回，避免后续的 `verifyOutcome` 或 `VerifyExhausted()` 用次生错误覆盖最初的偏离位置。
  - **区分 Replay 成败与历史 Agent 失败**：只要历史 `RunFailed` 的语义错误（`Kind`/`Code`）被忠实重现且事件全部耗尽，`ReplayRun` 返回 `err == nil`，并通过 `ReplayResult.AgentErr` 保留被重放的业务错误。

### 真实入口阻断（`replay/tripwire.go`）

```go
type TripwireRoundTripper struct {
    Target string // 被守卫的下游服务名称（如 "deepseek"），用于诊断提示
}

var _ http.RoundTripper = (*TripwireRoundTripper)(nil)

func (t *TripwireRoundTripper) RoundTrip(req *http.Request) (*http.Response, error)

type TripwireToolExecutor struct {
    Name string // 被守卫的真实工具名称，用于诊断提示
}

var _ agentscope.ToolExecutor = (*TripwireToolExecutor)(nil)

func (t *TripwireToolExecutor) Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error)
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `TripwireRoundTripper.RoundTrip` | 遵守 `http.RoundTripper` 契约，若 `req != nil && req.Body != nil` 则在不读取内容的前提下关闭请求体；随后立即返回 `*ReplayError{Kind: ErrKindTripwire}`，确保零网络请求发出。 |
| `TripwireToolExecutor.Execute` | 立即返回 `*ReplayError{Kind: ErrKindTripwire}`（附带工具名诊断），阻断对真实工具逻辑的调用。 |
| `tripwireError` | 构造带可选目标名称的 `*ReplayError{Kind: ErrKindTripwire}`；`RoundTrip` 与 `Execute` 均安全处理 `nil` 接收者与空 `Target`/`Name`。 |

- **关键设计原因**：
  - **传输层守卫优于仅包一层接口**：`TripwireRoundTripper` 直接注入 `deepseek.Client` 的 `*http.Client`，即便代码绕过 `ReplayModel` 直接调用 `deepseek.Adapter` 或 `deepseek.Client`，也会在发送任何 HTTP 请求前被阻断。
  - **不泄露敏感载荷**：阻断时直接关闭而不读取 `req.Body`，错误信息中仅包含静态目标名，避免将请求体中的业务数据或凭证带入诊断日志。

### 文件 Replay 入口（`replay/file.go`）

```go
type SnapshotLoader interface {
    Load(context.Context, io.Reader) (snapshotfile.LoadedSnapshot, error)
}

func OpenFileSession(ctx context.Context, loader SnapshotLoader, src io.Reader) (*Session, error)
```

`OpenFileSession` 从已打开的 `io.Reader` 加载文件，先检查 `LoadedSnapshot.Format == snapshotfile.ReplaySnapshot`，再调用 `NewSession` 验证录制完成状态和相邻调用。Diagnostic Export 即使通过文件与领域校验，也会在格式检查处拒绝；文件路径的打开与关闭由调用方负责。

### 包位置

```text
replay/error.go   — ReplayErrorKind、ReplayError、RecordedCallError
replay/session.go — SnapshotReader、Session、OpenSession、NewSession 及游标消费方法
replay/matcher.go — Mismatch、MatchModelRequest、MatchToolCall 及安全 JSON 语义比较
replay/runner.go  — ReplayResult、ConfigComparer、ReplayRun、verifyOutcome
replay/model.go   — ReplayModel，匹配并回放模型调用
replay/tool.go    — ReplayToolExecutor，匹配并回放工具调用
replay/tripwire.go — TripwireRoundTripper、TripwireToolExecutor
replay/file.go — SnapshotLoader、OpenFileSession；只接受 Replay Snapshot
```


# 第七层：示例入口与工具（`cmd/demo/` & `internal/demotools/`）

### 示例工具（`internal/demotools/product.go`）

```go
func ProductTools() []agentscope.RegisteredTool
```

提供本地静态商品目录（`P1001`、`P1002`）的两个只读工具：`get_product_info`（返回商品名称、价格、币种）和 `get_inventory`（返回可用库存数量）。入参经 `json.NewDecoder` + `DisallowUnknownFields()` 校验为单一 JSON 对象且拒绝空白/未知 `product_id`。

### 三模式入口与配置（`cmd/demo/main.go`）

```go
type demoMode string // "live" | "record" | "replay"

type demoOptions struct {
    mode     demoMode
    runID    string
    input    string
    hasInput bool
}

type demoConfig struct {
    apiKey   string
    model    string
    baseURL  string
    mysqlDSN string
}

type demoAgentSnapshot struct {
    AgentType    string                     `json:"agent_type"`
    AgentVersion string                     `json:"agent_version"`
    ModelName    string                     `json:"model_name"`
    MaxModelCall int                        `json:"max_model_call"`
    TimeoutMS    int64                      `json:"timeout_ms"`
    SystemPrompt string                     `json:"system_prompt"`
    Parameters   agentscope.ModelParameters `json:"parameters"`
}
```

| 函数 | 职责与实现说明 |
| --- | --- |
| `parseDemoArgs` | 基于独立 `flag.NewFlagSet` 解析 `-mode`（默认 `record`）、`-run-id`（仅 `replay` 允许且必填）与位置参数用户输入。 |
| `loadDemoConfig` | 按模式校验环境变量及 `.env` 回退：`live` 仅要求 `DEEPSEEK_API_KEY`；`record` 要求 `DEEPSEEK_API_KEY` 与 `AGENTSCOPE_MYSQL_DSN`；`replay` 仅要求 `AGENTSCOPE_MYSQL_DSN`（不要求 API Key）。 |
| `buildDemoAgentConfig` / `executeDemoAgent` | 为三种模式构建同一份 `demoagent.AgentConfig`、`demoAgentSnapshot` 与空白回答校验逻辑，避免配置漂移。 |
| `runLive` | 直接装配 `deepseek.Adapter` 与 `demotools.ProductTools()` 执行，不连接 MySQL。 |
| `runRecord` / `recordDemo` | 连接 MySQL 并自动执行 `mysql.MigrateUp`，通过 `RecordingModel`、`RecordingToolExecutor` 与 `RecordRun` 录制运行；无论成功还是失败（`StartRun` 自身失败除外）均输出 `Run ID`，便于后续重放。 |
| `runReplay` | 只读连接 MySQL（不执行迁移），通过 `replay.OpenSession` 加载指定 `-run-id` 的录制；未传位置参数时默认沿用历史 `session.Run().Input`；使用 `ReplayModel` 与 `ReplayToolExecutor` 并经结构化配置比对执行 `replay.ReplayRun`，准确复现历史失败时输出诊断结果。 |


# 第八层：只读快照与 Run 查询（`recording/` & `runquery/`）

> **当前实现范围**：M2.1 将 Run 与事件统一为可供 Inspect、文件导出和 Replay 消费的只读聚合。读取时校验记录的结构；是否可重放继续由第六层的 Session 判断。

## Snapshot、RunSummary 与错误（`recording/snapshot.go`）

```go
var ErrRunNotFound = errors.New("run not found")

// Snapshot 仅包含 Run 与按 Sequence 升序排列的事件，供 Replay、Inspect 与文件导出使用。
type Snapshot struct {
    Run    Run
    Events []ExecutionEvent
}

func (s Snapshot) Validate() error

// RunSummary 仅包含 Run 的七个摘要字段，供列表查询使用。
type RunSummary struct {
    ID              string          `json:"id"`
    AgentType       string          `json:"agent_type"`
    AgentVersion    string          `json:"agent_version"`
    Status          RunStatus       `json:"status"`
    RecordingStatus RecordingStatus `json:"recording_status"`
    StartedAt       time.Time       `json:"started_at"`
    FinishedAt      *time.Time      `json:"finished_at,omitempty"`
}
```

`Snapshot` 表示同一次读取中得到的 Run 与按 `Sequence` 升序排列的事件。文件格式、Schema Version 和诊断处理记录放在 `snapshotfile.LoadedSnapshot`，不写入该领域类型。`RunSummary` 固定为七个摘要字段；列表查询不读取 `Input`、`Config`、`Output` 或错误正文。需要完整内容时，再按 Run ID 读取 Snapshot。

`Snapshot.Validate()` 检查的内容如下：

| 校验项 | 当前规则 |
| --- | --- |
| Run 基础信息 | `ID`、`AgentType`、`AgentVersion` 非空且无首尾空格；`StartedAt` 非零；非 nil 的 `Config` 为合法 JSON。`Run.Error` 与 `Run.Output` 不得同时存在；`RecordedError` 非 nil 时要求 `Kind`、`Message` 非空。 |
| 首事件 | Events 非空，第一条为 `run_started`，时间值与 `Run.StartedAt` 相等；其他位置不能再次出现 `run_started`。 |
| 事件归属与顺序 | 第 `i` 条事件的 `RunID == Run.ID` 且 `Sequence == i + 1`；每条事件调用 `ExecutionEvent.Validate()`，检查 Kind 对应的必需与互斥载荷。 |
| `running` | `FinishedAt == nil`，最后一条不是 `run_finished`；录制状态为 `pending` 或 `failed`。运行中的已完成调用和未完成 Started 均可保留。 |
| `succeeded` / `failed` | `FinishedAt` 非 nil、不得早于 `StartedAt`；最后一条为 `run_finished`，时间值与 `FinishedAt` 相等；录制状态为 `complete` 或 `failed`。`run_finished` 只能位于末尾。 |
| 结束结果 | `run_finished` 的 Output 与 Run.Output 相等；事件 Error 优先对应 Run.Error，若 Run 没有 Output 和 Error，则对应 Run.RecordingError。比较结果字段时不从 `Status` 推导错误内容。 |
| 调用配对 | Started 的 `CallID` 在整个 Run 中不得重用；Finished 必须找到此前尚未结束、类型一致的 Started；工具调用的 `ToolName` 也须一致。拒绝重复 Started、重复 Finished、先 Finished 后 Started 及错配。 |
| 录制完整性 | `RecordingComplete` 不允许留下未配对 Started；`RecordingPending` / `RecordingFailed` 可以保留未配对 Started，供 Inspect 显示中断位置。 |

Started 与 Finished 通过 `CallID` 配对，可以交错；`Snapshot.Validate()` 不要求它们相邻，也不要求事件时间随 Sequence 单调递增。读取结果只在上述结构成立时返回；错误用 `recording.ErrInvalidRecording` 包装，可由 `errors.Is` 识别。内存和 MySQL 读取层另核对 `Run.LastSequence == uint64(len(Events))`。文件格式不保存 `LastSequence`，导入时由事件数回填。

- **设计原因**：读取层只认定“这份记录的结构是否可信”。因此一份录制失败、末尾留有 Started 的 Snapshot 可以定位故障；`replay.NewSession` 还要求 `RecordingComplete`、没有 `RecordingError` 且调用事件相邻，结构合法并不自动赋予重放资格。

## 两种 Snapshot 读取实现

```go
func (r *InMemoryRecorder) Snapshot(ctx context.Context, runID string) (Snapshot, error)
func (r *mysql.Recorder) Snapshot(ctx context.Context, runID string) (recording.Snapshot, error)
```

| 实现 | 读取与错误语义 |
| --- | --- |
| `InMemoryRecorder.Snapshot` | 检查 Recorder、Context 和取消状态；在锁内复制 Run 与全部事件及可变载荷，核对 `LastSequence`，调用 `Snapshot.Validate()` 后返回独立副本。Run 不存在时包装 `ErrRunNotFound`。 |
| `mysql.Recorder.Snapshot` | 在只读 `REPEATABLE READ` 事务中读取 Run 与按 Sequence 排序的事件；核对 `LastSequence`、MySQL JSON 列与 `payload_bytes` 的语义一致性，再执行共享校验；事务提交成功才返回。`readRun` 将 `sql.ErrNoRows` 包装为 `ErrRunNotFound`，数据库和 Context 故障保留各自错误链。 |

MySQL 的 `payload_bytes` 保存写入时序列化的原始载荷；`readEvents` 先验证它与 JSON 列一致，再从这些字节还原事件。这样既能检查存储冗余副本是否冲突，也避免 MySQL JSON 规范化改变载荷中的数字表示。Run ID 不存在与存储损坏是两类错误，调用方分别检查 `ErrRunNotFound` 与 `ErrInvalidRecording`。

## RunFilter、RunCursor 与 RunPage（`runquery/query.go`）

```go
const DefaultLimit = 20

// RunCursor 用于 Run 列表查询的游标分页，表示上一页最后一条已返回记录的开始时间与 ID。
type RunCursor struct {
    StartedAt time.Time `json:"started_at"`
    ID        string    `json:"id"`
}

// RunPage 是 Run 列表查询的分页结果，包含当前页的 Run 摘要与下一页游标（若有）。
type RunPage struct {
    Runs       []recording.RunSummary `json:"runs"`
    NextCursor *RunCursor             `json:"next_cursor,omitempty"`
}

// RunFilter 用于列表查询的可选筛选条件，支持 Agent 类型、状态、录制状态、时间范围、分页限制和游标。
type RunFilter struct {
    AgentType       string
    Status          recording.RunStatus
    RecordingStatus recording.RecordingStatus
    StartedAtFrom   *time.Time
    StartedAtTo     *time.Time
    Limit           int
    Cursor          *RunCursor
}

// RunLister 定义了 Run 列表查询接口，返回分页结果。目前分别有 InMemoryRecorder 与 mysql.Recorder 两个实现。
type RunLister interface {
    ListRuns(context.Context, RunFilter) (RunPage, error)
}

func (f RunFilter) Validate() error
func CeilMicrosecond(t time.Time) time.Time
```

`RunFilter.Validate()` 在访问数据库之前检查 `Limit` 为 `1–100`；非空的两种状态只能取对应已知枚举；时间边界非 nil 时不能为零，两个边界同时存在时必须满足 `From < To`。游标非 nil 时需要非空 ID、非零开始时间，且游标时间已处在微秒刻度。`Limit == 0` 也会报错：CLI 负责在构造 Filter 时以 `DefaultLimit` 填入默认值，不由存储层猜测调用方是否省略了参数。

时间范围为左闭右开，即 `started_at >= StartedAtFrom` 和 `started_at < StartedAtTo`。`CeilMicrosecond` 先转 UTC，再向上取整至微秒；两个边界都如此处理，才能在 MySQL `DATETIME(6)` 上保留纳秒输入的比较语义。游标取数据库实际读出的时间，不用原始输入的纳秒值代替。

## MySQL ListRuns（`internal/storage/mysql/list_runs.go`）

```go
var _ runquery.RunLister = (*Recorder)(nil)

func (r *Recorder) ListRuns(ctx context.Context, filter runquery.RunFilter) (runquery.RunPage, error)
```

`ListRuns` 查询 `runs` 的七个摘要列，不读取 `execution_events` 或完整业务 JSON；可选筛选以 SQL 占位参数拼装。排序固定为 `started_at DESC, id DESC`。游标表示“上一页最后一条已经返回的记录”，下一页附加：

```sql
AND (started_at < ? OR (started_at = ? AND id < ?))
ORDER BY started_at DESC, id DESC
LIMIT ? -- filter.Limit + 1
```

多读一条只用于判断是否还有下一页；若有，丢弃额外记录，`NextCursor` 取本页**实际返回的最后一条**的 `StartedAt` 与 `ID`。下一页要带上原 Agent 类型、状态、录制状态及时间范围。相同 `started_at` 的 Run 依 ID 稳定排序；游标分页不保证多次请求之间的数据库快照一致性，并发新增、删除或更新会改变后续页所见内容。

`migrations/002_run_query.up.sql` 在 `runs(started_at, id)` 上建立 `idx_runs_started_at_id`，对应 Down 删除索引；`001_recording` 的表结构保持原状。当前实现只提供游标分页，未提供偏移量分页接口。

## 包位置

```text
recording/snapshot.go                  — Snapshot、Validate、RunSummary、ErrRunNotFound
recording/memory.go                    — InMemoryRecorder.Snapshot、独立副本与 LastSequence 核对
runquery/query.go                      — RunFilter、RunCursor、RunPage、RunLister、CeilMicrosecond
internal/storage/mysql/snapshot.go     — 一致性事务读取及存储专属校验
internal/storage/mysql/list_runs.go    — 摘要查询、筛选和游标分页
migrations/002_run_query.up.sql        — Run 列表索引
migrations/002_run_query.down.sql      — 删除 Run 列表索引
```

# 第九层：快照文件与展示保护（`snapshotfile/`）

> **当前实现范围**：M2.1 定义 Replay Snapshot 与 Diagnostic Export 两种独立文件类型。文件均可离线加载并供 Inspect 使用；只有 Replay Snapshot 能继续进入 `replay.OpenFileSession`，且仍须满足 Replay Session 的完整性条件。

这一层的职责是定义文件格式、提供文件读写接口、实现 Replay Snapshot 的加载与 Replay Session 构造，以及提供 Diagnostic Export 的离线检查与展示。Replay Snapshot 与 Diagnostic Export 的 Payload 都映射到同一个领域类型 `recording.Snapshot`，但文件格式不同，前者用于重放，后者仅用于诊断。

## 文件标识、公共 Envelope 与 LoadedSnapshot（`snapshotfile/file.go`）

```go
type Format string

const (
    ReplaySnapshot   Format = "agentscope.replay-snapshot"
    DiagnosticExport Format = "agentscope.diagnostic-export"
    SchemaVersion           = "1.0.0"
    MaxFileBytes             = 16 << 20
)

// LoadedSnapshot 是 Loader 返回的文件载荷与元数据，`Snapshot` 为领域类型，`Format` 用于区分 Replay Snapshot 与 Diagnostic Export，`Diagnostic` 仅在诊断格式中非 nil。
type LoadedSnapshot struct {
    Snapshot   recording.Snapshot
    Format     Format
    Diagnostic *DiagnosticMetadata
}

// Envelope 是文件顶层结构，包含格式、版本、载荷和完整性摘要。Payload 由 `payloadDTO` 映射到领域 Snapshot。
type envelope struct {
    Format        Format          `json:"format"`
    SchemaVersion string          `json:"schema_version"`
    Payload       json.RawMessage `json:"payload"`
    Integrity     integrity       `json:"integrity"`
}

// Integrity 用于文件完整性校验，`Algorithm` 固定为 `"sha256"`，`Digest` 为 Base64 编码的 SHA256 摘要。
type integrity struct {
    Algorithm string `json:"algorithm"`
    Digest    string `json:"digest"`
}
```

`envelope` 和 `integrity` 是包内 DTO，文件顶层只能包含 `format`、`schema_version`、`payload`、`integrity` 四项。Replay Snapshot 的 Payload 必须且只含 `run`、`events`；Diagnostic Export 的 Payload 还必须包含 `diagnostic` 处理元数据。两种格式都从同一个 `recording.Snapshot` 映射，不在领域类型中存放文件格式与版本。加载返回的 `LoadedSnapshot.Format` 用于区分数据来源，`Diagnostic` 仅在诊断格式中非 nil。

`SchemaVersion` 当前明确支持 `1.0.0`。Loader 对其他版本直接报错，不因为主版本相同就推断兼容。`MaxFileBytes` 为 **16 MiB**，包括 Envelope 的全部 JSON 字节和空白；Loader 最多读取上限加一字节来识别超限，Writer 也在写入前检查最终文件长度。

### Payload DTO 边界（`snapshotfile/dto.go`）

```go
type payloadDTO struct {
    Run        runDTO              `json:"run"`
    Events     []eventDTO          `json:"events"`
    Diagnostic *DiagnosticMetadata `json:"diagnostic,omitempty"`
}

type runDTO struct {
    ID              string                    `json:"id"`
    AgentType       string                    `json:"agent_type"`
    AgentVersion    string                    `json:"agent_version"`
    Input           string                    `json:"input"`
    Config          json.RawMessage           `json:"config,omitempty"`
    Status          recording.RunStatus       `json:"status"`
    RecordingStatus recording.RecordingStatus `json:"recording_status"`
    Output          *messageDTO               `json:"output,omitempty"`
    Error           *errorDTO                 `json:"error,omitempty"`
    RecordingError  *errorDTO                 `json:"recording_error,omitempty"`
    StartedAt       time.Time                 `json:"started_at"`
    FinishedAt      *time.Time                `json:"finished_at,omitempty"`
}

type eventDTO struct {
    RunID    string              `json:"run_id"`
    Sequence uint64              `json:"sequence"`
    Kind     recording.EventKind `json:"kind"`
    CallID   string              `json:"call_id,omitempty"`
    At       time.Time           `json:"at"`
    Payload  json.RawMessage     `json:"payload"`
}
```

文件 DTO 与 `recording.Run`、`ExecutionEvent` 是显式转换关系，不直接把领域结构体序列化为文件格式。`RunDTO` 不含 `LastSequence`：导出时检查非零的领域 `LastSequence` 与事件数相符；导入时用 `uint64(len(Events))` 回填。Events 在文件数组中的顺序就是 Sequence 顺序，要求从 `1` 起连续递增。时间导出为 UTC 的 RFC3339Nano；导入要求带时区的 RFC3339 时间，纳秒精度保留。比较 Run/事件边界时按时间值判断，不要求原字符串的时区写法相同。

`Config` 可为任意单个合法 JSON 值，保持以下区别：

| 领域 `Config` | 文件字段 | 加载后的值 |
| --- | --- | --- |
| `nil` | 缺失 | `nil` |
| `json.RawMessage("null")` | `"config": null` | 显式 JSON `null` |
| `{}`、`[]`、字符串、数字、布尔等 | 对应 JSON 值 | 对应 JSON 值 |
| 非 nil、长度为零 | 导出时报错 | 不会静默按缺失处理 |

领域 JSON 的原始空白与键顺序不保证经 DTO 往返后保持不变；业务值的 JSON 数字精度通过 RawMessage/`UseNumber` 路径处理。`RunDTO.Input` 是必需字段，空字符串合法，缺失或 `null` 均拒绝。`tools` 和 `tool_calls` 在无值时可省略；出现时必须是数组，不能用 `null` 代替。

### Kind 对应的事件 Payload

`EventDTO.Payload` 在文件中必须存在且是对象；`run_started` 使用空对象 `{}`。解码时先按事件 Kind 检查字段集合，再映射到领域 `ExecutionEvent`。调用事件需要 `call_id`，Run 的首尾事件不能携带它。

| Kind | Payload 必需字段 | 互斥与结构约束 |
| --- | --- | --- |
| `run_started` | 无 | 只能为 `{}`。 |
| `model_call_started` | `model_input` | `model_input` 递归检查 ModelRequest、Message、ToolDefinition、Parameters。 |
| `model_call_finished` | `model_output` 或 `error` | 二者恰有一个；响应中包含 `message`、`finish_reason`，可选 `usage`。 |
| `tool_call_started` | `tool_name`、`tool_input` | `tool_input` 必须是 JSON Object；其内部业务键不设固定白名单。 |
| `tool_call_finished` | `tool_name`、`tool_output` 或 `error` | 结果与错误恰有一个；`tool_output` 是合法的单个 JSON 值。 |
| `run_finished` | `output` 或 `error` | 二者恰有一个，并与 Run 结束结果一致。 |

`ModelRequest`、`ModelResponse`、`Message`、`ToolCall`、`Usage`、`RecordedError` 等都在 `dto.go` 中有私有 DTO。`ToolCall.Arguments`、`ToolDefinition.Parameters`、工具参数与结果等业务 JSON 保持开放；外层结构、字段名和类型仍受文件 Schema 约束。结束 Run 的 Output 与 Error 如何映射到 `run_finished`，以及未完成调用何时允许保留，均由 `Snapshot.Validate()` 核对。

## 严格解析（`snapshotfile/strict.go`）

```go
type check func(json.RawMessage) error

func object(data json.RawMessage, required, optional string, nested map[string]check) (map[string]json.RawMessage, error)
func shape(required, optional string, nested map[string]check) check
func checkEvent(data json.RawMessage) error
func checkEventPayload(kind recording.EventKind, data json.RawMessage) error
```

`object` 先按 Token 读取 JSON Object，检查 Key 的精确拼写、是否重复、必需字段是否出现及字段值能否为 `null`；嵌套受控 DTO 递归使用对应的 `check`。再将原始字节解码成私有 DTO，不依赖 `encoding/json` 对大小写、重复 Key 或缺失字段的宽松行为。顶层还拒绝一个完整 JSON 值之后的尾随数据。事件的 `payload` 虽是 RawMessage，也必须按 Kind 通过 `checkEventPayload`；开放的只是指定业务 JSON 值内部。

`RunDTO` 的状态枚举、非零时间、首尾事件、相同 Run ID、结束结果与 `CallID` 配对继续由领域校验处理；`DiagnosticMetadata` 的路径还须单独做具体节点与目标校验。文件中的 `config: null` 是唯一允许显式 JSON `null` 的开放值之一，其他受控字段按 DTO 约束处理。发现任一无效结构时，Loader 不返回部分 Snapshot。

## Integrity 与导入导出顺序

摘要输入的编码约定是：

```text
SHA256(D || L(F) || F || L(V) || V || L(P) || P)
D = UTF-8("agentscope.snapshot.integrity.v1")
F = UTF-8(format)
V = UTF-8(schema_version)
P = 文件中最终保存的 payload 原始 JSON 字节
L(x) = uint32 大端表示的 x 字节长度
```

域标识 `D` 无长度前缀；格式、版本和 Payload 三段各有四字节长度前缀。`integrity.algorithm` 必须为 `sha256`，`digest` 为计算得到的 64 字符小写十六进制串。Loader 直接对文件中的 Payload 原始字节验算，再进行 DTO 与领域解码；不能先把 Payload 解析并重新序列化后再比较。Diagnostic Export 的摘要覆盖处理后真正写入的 Payload，包含 `diagnostic` 元数据。SHA-256 可发现意外损坏或未同步更新摘要的修改，不提供来源认证。

```go
type Loader struct{}

func (Loader) Load(ctx context.Context, src io.Reader) (LoadedSnapshot, error)
func WriteReplaySnapshot(dst io.Writer, snapshot recording.Snapshot, credentials ...string) error
func WriteDiagnosticExport(dst io.Writer, snapshot recording.Snapshot, options DiagnosticOptions) error
func Redact(snapshot recording.Snapshot, options DiagnosticOptions) (LoadedSnapshot, error)
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `Loader.Load` | 检查非 nil Context 与 Reader、取消状态；限量读取，验证 UTF-8、Envelope 字段、格式与版本、Integrity、类型化 DTO、Run/Event 结构和诊断元数据；成功后返回 `LoadedSnapshot`。 |
| `WriteReplaySnapshot` | 先校验领域 Snapshot 和事件数量，扫描已知凭证模式及调用方明确传入的凭证；若发现凭证则拒绝导出，原始业务载荷不做脱敏或截断。 |
| `WriteDiagnosticExport` | 在数据副本上按凭证保护、自定义脱敏、文本截断的顺序形成 Diagnostic Payload；写入处理元数据后重验 DTO 与 Run/Event 结构。 |
| `Redact` | 使用与 Diagnostic Export 相同的处理流程返回经校验的内存 `LoadedSnapshot`，供 Inspect 的文本和 JSON 报告共享展示规则。 |
| `writeEnvelope` | 预先构造、校验完整 Envelope 与上限，确认编码的 Payload 字节正是摘要输入，最后调用一次 `dst.Write` 并检查短写。它不负责打开、关闭、Flush 或重命名目标文件。 |

`ErrFileTooLarge` 标记大小上限错误；文件内容校验失败包装 `ErrInvalidFile`，加载 Reader 本身的 I/O 错误保持原有错误。`ErrCredentials` 表示发现凭证或敏感的 JSON Key，具体保护规则见下节。Writer 在前期校验失败时向目标写入零字节；一旦进入实际 I/O，Writer 报错或短写仍可能在目标中留下部分字节，文件级提交由 CLI 处理。

## 诊断元数据与脱敏规则（`snapshotfile/protect.go`）

```go
// ProcessedPath 表示在 Snapshot 中命中的具体 JSONPath，`Target` 用于定位同类调用的实例位置，`Path` 是 RFC 9535 JSONPath。
type ProcessedPath struct {
    Target string `json:"target"`
    Path   string `json:"path"`
}

// DiagnosticMetadata 记录 Diagnostic Export 的处理元数据，包括使用的策略版本、实际文本上限、脱敏和截断命中的路径。
type DiagnosticMetadata struct {
    PolicyVersion  string          `json:"policy_version"`
    MaxTextBytes   int             `json:"max_text_bytes"`
    RedactedPaths  []ProcessedPath `json:"redacted_paths"`
    TruncatedPaths []ProcessedPath `json:"truncated_paths"`
}

// RedactionRule 定义了针对 Snapshot 中某个 Target 的 JSONPath 的脱敏规则。
type RedactionRule struct {
    Target string `json:"target"`
    Path   string `json:"path"`
}

type RedactionPolicy struct {
    Rules []RedactionRule `json:"rules"`
}

// DiagnosticOptions 包含 Diagnostic Export 的脱敏和截断配置，包括凭证保护策略、额外截断规则、最大文本字节数和显式凭证列表。
type DiagnosticOptions struct {
    Redaction    RedactionPolicy
    Truncate     []RedactionRule
    MaxTextBytes *int
    Credentials  []string
}

const DefaultMaxTextBytes = 4096

func ValidateOptions(options DiagnosticOptions) error
func ProtectText(text string, credentials ...string) string
```

`RedactionRule.Path` 是相对 Target 文档执行的 RFC 9535 JSONPath；首版允许的 Target 为 `run.config`、`run.input`、`run.output`、`model.request`、`model.response`、`tool.input`、`tool.output`。创建规则时检查 Target 和 JSONPath 语法，未知 Target 或无效 Path 返回错误。对重复的调用实例分别求值；多条规则选择同一具体路径时只处理并记录一次。`Truncate` 可选择默认范围以外的业务 JSON 文本。

处理发生在由 Snapshot 编码产生的独立 JSON 树上，顺序固定为：

1. **强制凭证保护**：检查已知的 API Key、Authorization、Password、Token、DSN、Cookie 等 Key 与文本模式，并检查 `Credentials` 显式给出的非空值；即使 `MaxTextBytes == 0`，这一步也会执行。包含敏感信息的 JSON 属性名无法通过替换值消除，直接返回 `ErrCredentials`。
2. **自定义脱敏**：对 JSONPath 命中的具体节点执行类型保持式替换；同一节点只处理一次。
3. **逐字段截断**：处理默认文本范围及 `Truncate` 指定的额外字符串，并记录真正超限的路径。标识、枚举、结构性 Key 和调用序号不参与默认截断。
4. **结果校验**：形成 `DiagnosticMetadata`，重新检查 DTO、命中路径与 Run/Event 关系；如果脱敏导致必需标识、错误语义或 Run/结束事件副本不一致，返回错误，不回退输出原始值。
5. **序列化与摘要**：将最终包含 `diagnostic` 的 Payload 编码，计算前节摘要，写入 Envelope。

| 原 JSON 值 | 替换后的值 |
| --- | --- |
| 字符串 | `"[REDACTED]"` |
| 数字 | `0` |
| 布尔值 | `false` |
| `null` | 保持 `null` |
| Object | 保留 Key，递归替换后代值 |
| Array | 保留元素个数与顺序，递归替换每个元素 |

默认文本范围覆盖 Run Input、消息 Content、工具定义 Description、错误 Message 及已识别的工具输出文本；开放业务 JSON 中的其他字符串由 `Truncate` 规则显式选择。默认上限是每个文本值 **4096 UTF-8 字节**，不是整个文件的大小限制。超限时保留不超过 `MaxTextBytes - len("...[TRUNCATED]")` 字节的最长完整 UTF-8 前缀，再附上固定标记；标记计入上限。`MaxTextBytes == nil` 采用默认值，指针指向 `0` 则关闭可配置的截断；负值或小于标记长度的正值为配置错误。先保护凭证再截断，避免留下可识别凭证的片段。

`DiagnosticMetadata.PolicyVersion` 当前为 `"1"`，`MaxTextBytes` 记录本次实际使用的上限。`RedactedPaths` 和 `TruncatedPaths` 为具体命中的规范化 JSONPath，含 `run` 或 `events` 下的实例位置；同时记录 `Target`，方便定位多次同类调用。没有命中时写空数组 `[]`。Loader 检查路径不重复，并确认每条路径确实指向文件中的一个节点且 Target 与节点位置一致；元数据不保存原始值或原始文本长度。

- **关键设计原因**：Replay Snapshot 保留业务载荷供严格重放，须按受保护文件管理；Diagnostic Export 可以用于分享与检查，但自定义业务敏感字段仍需调用方提供规则。`LoadedSnapshot.Format` 与处理元数据使后续消费者能识别已经改写过的值，不能把 `[REDACTED]` 当作历史运行的真实输入或输出。

## 文件 Replay 入口与包位置

`replay.OpenFileSession` 在第六层已经给出签名。它先由 `SnapshotLoader.Load` 校验文件；只接受 `Format == ReplaySnapshot`，再调用 `NewSession` 检查 `RecordingComplete`、无 `RecordingError` 和相邻调用。Diagnostic Export 即使通过 Loader 校验，也会在格式检查处拒绝；格式正确但不完整的 Replay Snapshot 同样不能重放。文件的打开与关闭由调用方负责，Loader 不根据路径查询文件，也不将文件不存在映射成 `ErrRunNotFound`。

```text
snapshotfile/file.go    — Format、LoadedSnapshot、Loader、Writer、摘要与文件大小限制
snapshotfile/dto.go     — Run、Event、Model、Tool、Error 等私有 DTO 与双向映射
snapshotfile/strict.go  — Envelope、DTO 与事件 Payload 的递归严格解析
snapshotfile/protect.go — 凭证检查、JSONPath 规则、脱敏、截断及诊断元数据
replay/file.go          — SnapshotLoader、OpenFileSession 与格式检查
testdata/snapshot-v1.json — 可离线加载的合成 Replay Snapshot
```

```mermaid
flowchart TD
    A["recording.Snapshot"] --> B["结构校验与 DTO 映射"]
    B --> C{"导出格式"}
    C -->|Replay Snapshot| D["检查凭证；命中则拒绝导出"]
    C -->|Diagnostic Export| E["强制凭证保护"]
    E --> F["JSONPath 自定义脱敏"]
    F --> G["逐字段截断并记录处理路径"]
    D --> H["最终 Payload"]
    G --> H
    H --> I["DTO 与 Run/Event 关系复验"]
    I --> J["SHA-256 绑定格式、版本和 Payload 原始字节"]
    J --> K["Envelope 写入文件"]
    K --> L["Loader 限量读取文件"]
    L --> M["校验格式、版本、摘要与 DTO"]
    M --> N["LoadedSnapshot"]
    N --> O["Inspect 可检查"]
    N --> P{"进入 Replay?"}
    P -->|Replay Snapshot| Q["NewSession 校验可重放性"]
    P -->|Diagnostic Export| R["拒绝重放"]
```

# 第十层：Trace 检查层（`inspect/`）

> **当前实现范围**：`inspect` 从已经通过结构校验的 Snapshot 构建步级视图，不新增 Step 持久化表，也不改变 Run/Event 的原始事实。完整、运行中及录制失败的 Run 都可展示；来自诊断文件的报告会携带其处理来源。

Trace 是按调用顺序的 Step 列表，Step 由 Started/Finished 配对形成。每个 Step 记录调用类型、开始与结束时间、输入输出、错误信息和在 Run 中的事件位置。Trace 还派生出 TraceSummary，统计模型/工具调用数、完成/未完成/失败步骤数、总耗时和 Token 使用情况。

`inspect` 包的职责是从 Snapshot 派生出可供展示的 Trace 与 TraceSummary，供 CLI、Web UI 或其他工具使用。它不修改 Snapshot，也不写入数据库或文件。

## Trace 与 Step（`inspect/trace.go`）

```go
type StepKind string

const (
    ModelStep StepKind = "model"
    ToolStep  StepKind = "tool"
)

type StepStatus string

const (
    StepPending   StepStatus = "pending"
    StepSucceeded StepStatus = "succeeded"
    StepFailed    StepStatus = "failed"
)

type Trace struct {
    Run   recording.Run
    Steps []Step
}

type Step struct {
    Kind             StepKind                  `json:"kind"`
    CallID           string                    `json:"call_id"`
    StartedSequence  uint64                    `json:"started_sequence"`
    FinishedSequence *uint64                   `json:"finished_sequence,omitempty"`
    StartedAt        time.Time                 `json:"started_at"`
    FinishedAt       *time.Time                `json:"finished_at,omitempty"`
    ModelInput       *agentscope.ModelRequest  `json:"model_input,omitempty"`
    ModelOutput      *agentscope.ModelResponse `json:"model_output,omitempty"`
    ToolName         string                    `json:"tool_name,omitempty"`
    ToolInput        json.RawMessage           `json:"tool_input,omitempty"`
    ToolOutput       json.RawMessage           `json:"tool_output,omitempty"`
    Error            *recording.RecordedError  `json:"error,omitempty"`
}

func Build(snapshot recording.Snapshot) (Trace, error)
func (s Step) Status() StepStatus
func (s Step) Duration() *time.Duration
```

一个调用对应一个 Step：相同 `CallID` 的 Model 或 Tool Started/Finished 合并为一项，未配对的 Started 仍占一项。`run_started` 和 `run_finished` 只界定 Run，不生成 Step。

| 方法 | 职责与实现说明 |
| --- | --- |
| `Build` | 先调用 `snapshot.Validate()`；按事件顺序记录 Started，并以 `CallID` 找到对应的 Finished；Step 自然按 `StartedSequence` 排列。Run 与事件载荷以 `Clone()` 形成独立副本。 |
| `Step.Status` | `FinishedSequence == nil` 为 `pending`；有 Finished 且 `Error != nil` 为 `failed`；其余为 `succeeded`。不以 Run 的执行或录制状态推测未完成调用的结果。 |
| `Step.Duration` | 仅在有 Finished 时间且 `FinishedAt >= StartedAt` 时返回非 nil 时长；无结束时间或时间倒序时返回 `nil`。 |

`StartedSequence` 是步骤定位和排序依据；`FinishedSequence` 标明真正结束的位置。交错事件例如 Model Started → Tool Started → Tool Finished → Model Finished 也能各自配对。模型 Step 使用 `ModelInput`、`ModelOutput`；工具 Step 使用 `ToolName`、`ToolInput`、`ToolOutput`。无 Finished 的 Step 不填结束字段。`Build` 的输入须通过共享结构校验，所以不存在无对应 Started 的合法 Finished。

## TraceSummary 与 TokenUsageSummary

```go
type TokenUsageStatus string

const (
    TokenUsageComplete    TokenUsageStatus = "complete"
    TokenUsagePartial     TokenUsageStatus = "partial"
    TokenUsageUnavailable TokenUsageStatus = "unavailable"
)

type TokenUsageSummary struct {
    PromptTokens     int64            `json:"prompt_tokens"`
    CompletionTokens int64            `json:"completion_tokens"`
    TotalTokens      int64            `json:"total_tokens"`
    ReportedCalls    int              `json:"reported_calls"`
    MissingCalls     int              `json:"missing_calls"`
    Status           TokenUsageStatus `json:"status"`
}

type TraceSummary struct {
    ModelCalls     int               `json:"model_calls"`
    ToolCalls      int               `json:"tool_calls"`
    CompletedSteps int               `json:"completed_steps"`
    PendingSteps   int               `json:"pending_steps"`
    FailedSteps    int               `json:"failed_steps"`
    Duration       *time.Duration    `json:"duration_ns,omitempty"`
    Tokens         TokenUsageSummary `json:"tokens"`
}

func (t Trace) Summary() TraceSummary
```

`Summary()` 由 Run 和 Steps 按需派生，不写入 MySQL、Snapshot 文件或独立 Step 表。`CompletedSteps` 统计所有已有 Finished 的步骤，包含失败步骤；`PendingSteps` 统计没有 Finished 的步骤，`FailedSteps` 统计完成且有 RecordedError 的步骤。总耗时用 Run 的 `StartedAt` / `FinishedAt` 计算，缺失结束时间或时间倒序时为 `nil`；单步耗时遵守同一规则，不填伪造的零或负数。

Token 统计以模型 Step 为分母，包含成功、失败与未结束的模型调用。只有成功并且 `ModelOutput.Usage != nil` 的 Step 才把 Prompt/Completion/Total 数值计入合计；成功却未报告 Usage、失败及未结束的 Step 均计入 `MissingCalls`。始终满足：

```text
ReportedCalls + MissingCalls == ModelCalls
```

所有模型调用都有 Usage 时为 `complete`，一部分有 Usage 时为 `partial`，一个也没有时为 `unavailable`。零模型调用归入 `unavailable`；`partial` 与 `unavailable` 下，三个 Token 数字只表示已报告部分，不可当作 Run 的实际总消耗。这里的 Status 是用量覆盖情况，与 `Run.Status`、`RecordingStatus` 和 Step.Status 分开。

## 受保护的 Report 与数据来源

```go
type StepReport struct {
    Step
    Status   StepStatus     `json:"status"`
    Duration *time.Duration `json:"duration_ns,omitempty"`
}

type Report struct {
    Run              recording.Run                    `json:"run"`
    Steps            []StepReport                     `json:"steps"`
    Summary          TraceSummary                     `json:"summary"`
    SourceFormat     snapshotfile.Format              `json:"source_format,omitempty"`
    SourceDiagnostic *snapshotfile.DiagnosticMetadata `json:"source_diagnostic,omitempty"`
    Presentation     *snapshotfile.DiagnosticMetadata `json:"presentation"`
}

func NewReport(source snapshotfile.LoadedSnapshot, options snapshotfile.DiagnosticOptions) (Report, error)
```

`NewReport` 先调用 `snapshotfile.Redact(source.Snapshot, options)`，在受保护的副本上构造 Trace、StepReport 和 Summary；原始 Snapshot 保持不变。`SourceFormat` 表示输入文件类型，数据库来源时为空；`SourceDiagnostic` 保存输入 Diagnostic Export 已有的脱敏与截断记录；`Presentation` 保存**这一次展示**所执行的处理记录。二者分开，避免把原文件已经改写的数据误认作本次处理才产生的值。

CLI 的文本报告列出 Run 双状态、总耗时、各类 Step 数、Usage 覆盖及已报告 Token；每个 Step 展示开始/结束 Sequence、Kind、状态、工具名和可计算的耗时。文本与 `--json` 均消费同一 `Report`，并包含受保护的详细载荷；输入为诊断文件时保留来源处理记录。

- **设计原因**：Trace 是只读视图，保留事件的真实 Sequence 和未完成调用，后续 Diff 与 Evaluator 可从同一 Run/Event 契约继续构造自己的结果。当前 `inspect` 仅提供聚合与展示，尚无 Diff 或评估判定。

## 包位置

```text
inspect/trace.go      — Trace、Step、Status、Duration、Summary、StepReport、Report
inspect/trace_test.go — 交错与未完成调用、时间、Usage 及展示保护测试
```

```mermaid
flowchart TD
    A["LoadedSnapshot 或 MySQL Snapshot"] --> B["NewReport：保护展示副本"]
    B --> C["Build：Snapshot.Validate"]
    C --> D["按 Sequence 扫描 Events"]
    D --> E{"事件 Kind"}
    E -->|调用 Started| F["创建 Step，记录 CallID 与起点"]
    E -->|调用 Finished| G["按 CallID 补齐终点与结果"]
    E -->|Run 边界| H["保留 Run 状态与起止时间"]
    F --> I["Trace：按 StartedSequence 排列 Steps"]
    G --> I
    I --> J["未配对 Started 保留为 pending"]
    J --> K["Step 状态、耗时与 Token 覆盖统计"]
    H --> K
    K --> L["Report：来源记录与本次展示处理记录"]
    L --> M["CLI 文本或 JSON 输出"]
```

# 第十一层：查询、检查与导出入口（`cmd/agentscope/`）

> **当前实现范围**：M2.1 交付 `runs`、`inspect`、`export` 三类纯数据命令。`cmd/demo` 仍是被测 Agent 的 Live/Record/Replay 演示入口；CLI 目前没有 `diff`、`eval` 或 `test` 命令。

## 命令与来源

| 命令 | 当前行为与来源 |
| --- | --- |
| `agentscope runs` | 从 MySQL 查询 Run 摘要；支持 `--agent-type`、`--status`、`--recording-status`、`--from`、`--to`、`--limit`、`--cursor` 与 `--json`。 |
| `agentscope inspect run <run-id>` | 从 MySQL 读取一致性 Snapshot，构造受保护的 Trace；支持 `--policy`、`--truncate-policy`、`--max-text-bytes` 和 `--json`。 |
| `agentscope inspect snapshot <path>` | 打开本地 Replay Snapshot 或 Diagnostic Export，经 Loader 校验后离线检查；支持同一组展示选项，不需要 MySQL DSN。 |
| `agentscope export run <run-id> --format replay` | 从 MySQL 读取 Snapshot，导出原始 Replay 文件；可选 `--out`、`--json`，不接受诊断处理选项。 |
| `agentscope export run <run-id> --format diagnostic` | 从 MySQL 导出经保护的 Diagnostic 文件；可选 `--out`、`--policy`、`--truncate-policy`、`--max-text-bytes` 和 `--json`。 |

`--from` 为包含的 RFC3339 时间下界，`--to` 为不包含的上界；CLI 默认 `--limit 20`。`--cursor` 是 `RunCursor` 的 JSON 经 Base64 URL 无填充编码后的文本；它不是数据库原生游标，也不单独携带原筛选条件。`runs --json` 返回 `runs` 列表和可选的字符串 `next_cursor`，CLI 会对摘要中的可能凭证文本做保护；未转义的游标 ID 若包含凭证则拒绝输出游标。

`--policy` 与 `--truncate-policy` 指向 JSON 策略文件，结构为 `{"rules":[{"target":"...","path":"..."}]}`；前者选择自定义脱敏节点，后者选择额外文本截断节点。命令行解析先检查策略 JSON 和规则合法性，再读取 Snapshot。`--max-text-bytes 0` 仅关闭可配置的文本截断，强制凭证保护仍执行。选项可放在来源、Run ID 或路径之后；`--json` 只改变输出格式，不绕开保护逻辑。

## 数据库配置与输出错误

```go
const dsnKey = "AGENTSCOPE_MYSQL_DSN"

type usageError struct { error }

func run(ctx context.Context, args []string, out, stderr io.Writer) int
func connect(ctx context.Context) (*mysqlstorage.Recorder, func(), error)
```

MySQL 命令先取环境变量 `AGENTSCOPE_MYSQL_DSN`，未设置时读取项目根目录 `.env`；空 DSN、无效格式或缺少数据库名作为配置错误。CLI 用 `sql.OpenDB` 装配 MySQL Recorder 并由调用方关闭连接。`inspect snapshot <path>` 只打开本地文件，无需数据库连接或 API Key。

| 退出码 | 实际语义 |
| --- | --- |
| `0` | 命令成功；无查询结果也是成功，文本输出 `No runs found`。 |
| `2` | 参数、选项或配置错误，包括非法筛选、时间、游标及策略配置。 |
| `3` | 文件读取、数据库访问、导出 I/O 或其他执行错误。 |

错误写到 stderr 前调用 `snapshotfile.ProtectText` 处理已知凭证模式及明确收集的环境变量、`.env` 中的凭证值。Inspect 的人类可读输出和 JSON 输出都基于 `inspect.Report`；导出命令的文本或 JSON 回执只含格式和受保护路径。

## export 的文件提交边界（`cmd/agentscope/export.go`）

```go
func atomicWrite(path string, write func(io.Writer) error) error
```

未传 `--out` 时导出到 `.agentscope/snapshots/`，该目录在 Git 忽略规则中；默认文件名为 `run-<id>.<format>.json`，不适合作为文件名的 ID 会先转为 SHA-256 十六进制串。CLI 在目标所在目录创建临时文件，调用相应 Writer，执行 `Sync`、`Close`，最后以 `os.Rename` 提交；写入、同步或关闭失败时清理临时文件。调用方指定 `--out` 时目标父目录须已存在。

文件 Writer 只保证预写入校验失败时目标 `io.Writer` 未收到字节；CLI 的同目录临时文件处理把这一点扩展到文件路径提交。原始 Replay 文件仍可能包含业务敏感值，默认目录与 `.gitignore` 为本地误提交提供保护，不替代按内容配置诊断脱敏策略。

## 当前阶段与后续设计

M2.1 的 Run 查询、文件快照、Trace Inspect 与 CLI `runs` / `inspect` / `export` 已有实现及工作记录。M2.2 的 Diff Engine、M2.3 的 Evaluator、M2.4 的 Regression Suite 和对应 CLI 命令仍见 [M2设计草案](./M2设计草案.md) 与 [里程碑二](../milestones/里程碑二-轨迹检查对比与回归评估.md)；本文不为未实现阶段写伪造的 Go 类型或函数签名。

## 包位置

```text
cmd/agentscope/main.go    — 子命令分发、帮助信息与退出码
cmd/agentscope/runs.go    — 列表筛选、游标编码与文本/JSON 输出
cmd/agentscope/inspect.go — MySQL/文件检查、受保护报告与文本/JSON 输出
cmd/agentscope/export.go  — 格式选择、Writer 调用与临时文件提交
cmd/agentscope/options.go — MySQL 连接、凭证收集、参数和诊断策略
```
