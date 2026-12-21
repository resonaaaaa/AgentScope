# AgentScope 核心类型与实现参考

新项目可先看 [SDK 公共契约](../reference/public-api.md) 和 [运行示例](../guides/README.md)。本文沿调用链解释各类型保存的证据、资源归属和失败边界。

AgentScope 按模型和工具的调用边界记录执行过程。一次 Run 先由 Agent 组织请求，经过组装层选定的 Provider 或替代实现。录制模式把每次调用的起止事件与 Run 结果写入存储。M3 SDK 按调用身份重放。原有的 Replay 依照事件序列验证当前执行，Inspect 将事件合成可查看的 Step，Diff 比较两份 Trace，Evaluator 对单条 Trace 执行规则并定位违规或证据缺口。

本文按依赖关系说明 AgentScope 的核心类型、接口和实现约定，涵盖 M1 的执行、录制与重放，M2.1 的 Run 查询、快照与轨迹检查，M2.2 的轨迹比较，M2.3 的确定性评估，以及 M2.4 的回归测试。第十一层说明 Diff，第十二层说明 CLI 的来源装配和报告输出，第十三层说明规则编译、证据判定与评估结果，第十四层说明 Suite 与 Go Testing Helper。 [M1 设计草案](./M1设计草案.md) · [M2 设计草案](./M2设计草案.md) · [测试说明](../testing.md)

**两条执行路径**　M3.1 引入 Scope 和 Run。M3.2 将同步模型、流式模型、模型声明工具和直接工具调用接入同一 Run。Agent 仍控制循环、并发调度和结束时机。下表按实际读写类型选择入口。 [架构指导](./M3架构指导.md) · [M3 设计草案](./M3设计草案.md) · [里程碑三](../milestones/里程碑三-通用%20Go%20Agent%20基础设施%20SD.md)

| 使用场景 | 执行与重放 | 事件和持久化 | 下游入口 |
| --- | --- | --- | --- |
| 既有 Demo 与 M2 回归 | `Model.Generate`、`LegacyToolRegistry`、`replay.Session` 顺序游标 | `recording.Snapshot`，原两张表与 1.0.0 文件 | Inspect、Diff、Eval、Suite、`agentscopetest` |
| M3 SDK | `Scope.StartRun`、Run 方法、每个 Run 独立的身份索引 | `[]agentscope.ExecutionEvent`，`storage/memory`、`storage/mysql` 与 2.0.0 文件 | `ModeReplay`、`trace.FromEvents`、`Describe`、`Align`、`CheckBudget` 和 Trace Suite |

M3.3 的 Eino 适配见第二层，M3.4 的公共存储和事件读取见第五、八层，统一轨迹的投影和分析见第十至十四层。M3.5 的观测接口见第一层。M3.6 的[外部消费用例](../../testdata/consumer/)覆盖独立项目可导入的接口。下文用 v1 和 v2 区分两代历史，分别对应 1.0.0 和 2.0.0 快照。

# 第一层：核心领域层（`agentscope/`）

Scope 为多个 Run 提供相同的运行模式和工具定义。每个 Run 独立跟踪调用身份和活动操作，Agent 决定调用顺序及何时结束。

```mermaid
flowchart TD
    A["Scope.StartRun"] --> B["Run 选择调用入口"]
    B --> C["ModelCall"]
    B --> D["StreamModelCall"]
    D --> E["Recv 逐块组装，Result 读取终态"]
    C --> F["成功响应与 ModelCallRef"]
    E --> F
    F -->|按声明执行| G["ExecuteTool"]
    B -->|按工具键执行| H["ExecuteToolDirect"]
    G --> I["工具结果交回 Agent"]
    H --> I
    I --> J{"Agent 是否继续"}
    F -->|无需工具| J
    J -->|继续| B
    J -->|结束| K["等待所有操作收尾，再提交 Run.Finish"]
    X["NewScopeWithObserver"] --> Y["RunObservation"] --> Z["CallObservation"]
```

## 观测接口与 Run 的生命周期

[Observer](../../agentscope/observer.go) 在 Run 和调用登记时接收标量信息。应用将 [asotel.New](../../observability/otel/observer.go) 创建的观察器传给 `NewScopeWithObserver`。原生 Go 和 Eino 经过同一组 Run 方法，旧版顺序装饰器不触发这些回调。

1. `Observer.StartRun` 返回 `RunObservation`。Run Span 继承入站上下文。已登记的调用通过 `StartCall` 取得执行上下文和 `CallObservation`，新增追踪信息时必须保留原有取消信号和期限。
2. 模型与工具都是 Run 的子 Span。声明工具用 Link 指向来源模型，直接工具没有这条关联。并发工具可独立结束。登记前被拒绝的调用只计入 `agentscope.call.rejections`。即使 Run 已结束，竞争失败的调用仍可能触发 `Reject`，因此观察器要并发安全、及时返回，不能重入 Run。
3. 调用与 Run 各自用 `End` 提交摘要。业务结果和录制提交结果分别读取。Replay 产生本次执行的 Span，统计线上耗时时要排除 replay 模式。ID 只进入 Span 属性，[指标](../../observability/otel/metrics.go)不使用调用键、工具名或原始载荷。

应用负责传播、采样和导出。等所有 Run 结束后关闭 Scope，再限时刷新并关闭遥测 Provider。需要离线重放时还要检查导出器是否联网。见[本地与 OTLP 示例](../../observability/otel/README.md)。

## Scope 和 Run 的生命周期

```go
type ScopeConfig struct {
    Mode           Mode
    Recorder       Recorder
    SnapshotReader SnapshotReader
    ToolRegistry   *ToolRegistry
}
type RunOptions struct {
    ReplaySourceRunID string
    Metadata          map[string]json.RawMessage
}
type RunOutcome struct {
    Status RunStatus
    Error  *RunError
}
type RunError struct { Code, Message string }

func NewScope(config ScopeConfig) (*Scope, error)
func NewScopeWithObserver(config ScopeConfig, observer Observer) (*Scope, error)
func (s *Scope) StartRun(ctx context.Context, opts RunOptions) (*Run, error)
func (s *Scope) ToolRegistry() *ToolRegistry
func (s *Scope) Close() error
func (r *Run) ID() string
func (r *Run) Finish(ctx context.Context, outcome RunOutcome) error
```

`NewScope` 要求显式选择模式。`ModeLive` 直接调用执行器，`ModeRecord` 要求 Recorder，`ModeReplay` 要求 SnapshotReader。只有 Replay 需要且允许填写无首尾空白的 `ReplaySourceRunID`。它指向历史 Run，当前 Run 仍生成新的 ID。Metadata 的键不能全为空白，值必须为合法 JSON，开始时复制每个值。连接池与注入对象由调用方管理。 [公共配置](../../agentscope/config.go) · [最终结果](../../agentscope/outcome.go) · [SDK 错误](../../agentscope/sdk_error.go) · [Scope](../../agentscope/scope.go)

Scope 可并发承载多个 Run。`StartRun` 在锁内登记，再在锁外写开始事件或读取并索引历史。失败时撤销登记。仍有活动 Run 时，`Close` 返回 `ErrScopeHasActiveRuns`。关闭成功后可重复关闭，新的 Run 收到 `ErrScopeClosed`。生命周期锁、事件提交锁分开，因此慢写入期间仍可检查活动状态。

每次调用先登记内部 Operation，再提交 Started。父 Context 或本次调用的 Context 都能触发取消。操作收尾在独立的 10 秒限时 Context 下尝试提交 Finished，完成取消清理后，在同一把 Run 锁内更新模型结果并移除活动项。执行和收尾同时出错时用 `errors.Join` 保留原因。 [运行时](../../agentscope/run.go) · [Operation](../../agentscope/operation.go) · [并发测试](../../agentscope/runtime_test.go)

| 调用 `Finish` 时的条件 | 状态与返回值 |
| --- | --- |
| 有活动调用或流 | 返回 `ErrRunHasActiveOperations`，保持 Open。等调用结束或主动关闭流后再提交。 |
| 结果非法或 Context 为 nil | 返回 `ErrInvalidConfig`。成功要求 Error 为空，失败要求有效错误，取消可选错误。错误的 Code 和 Message 均须含非空白内容。 |
| 开始最终提交 | 进入 Finishing，拒绝新 Operation 和再次收尾。已知的 Agent 失败可用 `RunStatusFailed` 明确提交，提交成功时返回 nil。 |
| 提交完成 | 成功进入 Finished，失败进入 FinishFailed。两者都清理并从 Scope 注销。终态再次提交有效结果返回 `ErrRunNotOpen`。 |

这里的 `agentscope.Run` 管理一次执行，`recording.Run` 则是第四层中的旧版录制数据。SDK 的 `RunOutcome` 只含 `succeeded`、`failed` 或 `cancelled` 及可选错误。模型响应与工具结果分别保存在对应调用的事件内。

## 模型、流与工具调用

```go
type ModelInvocationKey string
type ModelCallOptions struct { InvocationKey ModelInvocationKey }
type ModelExecutor interface {
    Call(context.Context, ModelRequest) (ModelResponse, error)
}
type StreamingModel interface {
    GenerateStream(context.Context, ModelRequest) (ModelStream, error)
}
type ModelStream interface {
    Recv() (Chunk, error)
    Close() error
}
func (r *Run) ModelCall(ctx context.Context, req ModelRequest, executor ModelExecutor,
    opts ModelCallOptions) (ModelResponse, ModelCallRef, error)
func (r *Run) StreamModelCall(ctx context.Context, req ModelRequest, model StreamingModel,
    opts ModelCallOptions) (*ModelCallStream, ModelCallRef, error)
func (ref ModelCallRef) ID() string
```

同步与流式模型共享 InvocationKey 空间。Record 和 Replay 必填，Live 可以省略。两个并发请求即使内容完全一致，也可以用不同的稳定键区分，例如 `plan-a` 与 `plan-b`。键在同一 Run 内唯一，不能有首尾空白。`ModelCallRef` 内部保存当前 Run 和调用的 ID，`ID()` 只公开调用 ID。同步调用成功才返回有效引用。流式入口先返回引用，模型完整成功前使用它执行工具会得到 `ErrInvalidModelCallRef`。 [同步入口](../../agentscope/model_call.go) · [流式入口](../../agentscope/model_stream.go)

同步模型返回后，`validResponse` 逐一检查工具声明。每项都必须有非空白的 ID 和名称，ID 在响应内唯一，Arguments 必须是 JSON 对象。违反约束返回 `ErrModelProtocol`。成功结果中的工具切片、参数字节和 Usage 会复制到 Run 内，后续对返回值的编辑不会改变来源校验依据。Live 和 Record 需要有效执行器。Replay 可以传 nil，SDK 从历史恢复响应。

### 从 Chunk 到完整响应

```go
type Chunk struct {
    Delta        ChunkDelta
    FinishReason *FinishReason
    Usage        *Usage
}
type ChunkDelta struct {
    Content   string
    ToolCalls []ToolCallDelta
}
type ToolCallDelta struct {
    Index int
    ID, Name, ArgumentsDelta string
}
func (s *ModelCallStream) Recv() (Chunk, error)
func (s *ModelCallStream) Result() (ModelResponse, error)
func (s *ModelCallStream) Close() error
```

`Chunk` 和 `ChunkDelta` 分别是模型调用和流式模型的块和增量数据。

1. 单个流同时只允许一个 Recv。重叠读取返回 `ErrConcurrentStreamRecv`。阻塞读取在终态锁外进行，底层 Close 须能解除阻塞。
2. Record 先提交 `model_stream_chunk`，再执行组装，成功后才把 Chunk 交给 Agent。若组装拒绝该块，事件中仍有原始证据。组装器先暂存本块所有工具变化，任一索引冲突时保留此前已接受的前缀。
3. Content 按到达顺序拼接。不同工具可交错传递片段，同一 Index 追加 ArgumentsDelta，已确定的非空 ID 和名称须一致。FinishReason 和 Usage 各至多出现一次。结束原因之后允许空块或仅携带尾部 Usage 的块。
4. 底层 EOF 触发完整性检查。工具索引必须从 0 连续，调用 ID 非空且唯一，名称非空，参数为 JSON 对象。组装器生成 Assistant 消息，缺省 FinishReason 保留零值。成功收尾后 Recv 返回 `io.EOF`，Result 返回完整响应的副本。
5. Result 不推进读取，终态发布前返回 `ErrModelCallNotComplete`。关闭、取消和 EOF 竞争同一个终态，底层只关闭一次。Close 返回资源关闭错误，提前关闭的调用错误 `ErrModelStreamClosed` 通过 Recv 和 Result 观察。 [流中断及原子组装测试](../../agentscope/calls_test.go)

### 工具来源与返回结果

```go
type ToolInvocationKey string
type ToolCallRequest struct {
    Name string
    Arguments json.RawMessage
}
type ToolError struct { Code, Message string }
type ToolResult struct {
    Output json.RawMessage
    Error *ToolError
}
type ToolExecutionResult struct {
    CallID string
    Result ToolResult
}
type ToolExecutor interface {
    Execute(context.Context, ToolCallRequest) (ToolResult, error)
}
func NewToolRegistry() *ToolRegistry
func (tr *ToolRegistry) Register(d ToolDefinition, e ToolExecutor) error
func (tr *ToolRegistry) Definitions() []ToolDefinition
func (tr *ToolRegistry) Execute(ctx context.Context, c ToolCallRequest) (ToolResult, error)
func (r *Run) ExecuteTool(ctx context.Context, ref ModelCallRef, call ToolCall,
    exec ToolExecutor) (ToolExecutionResult, error)
func (r *Run) ExecuteToolDirect(ctx context.Context, key ToolInvocationKey,
    call ToolCallRequest, exec ToolExecutor) (ToolExecutionResult, error)
```

`ExecuteTool` 以来源模型调用和声明的 `ToolCall.ID` 组成身份。引用必须属于当前 Run 的成功调用，名称与 Arguments 原始字节须匹配保存的声明。把 `{ "id":1 }` 改写成 `{"id":1}` 就会触发 `ErrToolCallMismatch`。模型终态额外保存原始参数字节，保证 JSON 往返后仍可检查。`ExecuteToolDirect` 使用 Agent 指定的非空键，独立于模型来源。两条路径都要求 JSON 对象参数。返回的 `CallID` 标识本次工具执行，和模型声明 ID 各有用途。 [工具执行](../../agentscope/tool_call.go) · [身份竞争测试](../../test/integration/sdk_test.go)

`ToolExecutorFunc`、自定义执行器和 Registry 都可传给 Run。注册时名称须合法且唯一，Parameters 须是 JSON 对象，执行器须有效。`Definitions` 按注册顺序返回深拷贝。Scope 持有创建时的只读快照。修改原注册表不会影响已创建的 Scope，向 `scope.ToolRegistry()` 注册返回 `ErrToolRegistryFrozen`。查询执行器后先释放读锁再调用，共享的执行器需自行保证并发安全。直接调用 Registry 只做分发，需录制时经 Run 传入 `scope.ToolRegistry()`。

成功输出须为合法 JSON，省略时规范化为 `null`。业务失败填写 `ToolResult.Error`，Code 和 Message 均须有效，Output 必须省略。冲突返回 `ErrInvalidToolResult`。执行失败走 Go error。Run 在调用前复制入参，返回时复制输出和业务错误，避免调用方修改已保存结果。

### 旧工具接入迁移

M3.2 将原来接收 `context.Context` 和 `json.RawMessage` 的执行器与注册表分别改名为 `LegacyToolExecutor` 和 `LegacyToolRegistry`。既有 `RegisteredTool.Executor`、Demo、顺序录制与重放装饰器、Tripwire 及 Go Testing Helper 使用这套契约。外部代码保留旧签名时需同步改名。采用 SDK 时将名称与参数放入 `ToolCallRequest`，通过 `Register(definition, executor)` 注册。旧注册表仍按名称排序，SDK 注册表按注册顺序返回。 [兼容实现](../../agentscope/legacy_tool.go) · [SDK 注册表](../../agentscope/tool_registry.go)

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

以下 `ToolDefinition` 由两代接口共用。`RegisteredTool` 和按名分发的旧注册表仍用于 M1、M2。
`ToolDefinition` 是一个结构体，表示模型可见的工具定义。
```go
type ToolDefinition struct {
    Name        string
    Description string
    Parameters  json.RawMessage
}
```
与`LegacyToolExecutor`不同，`ToolDefinition`只包含工具的定义信息，而不包含执行逻辑。

---
`LegacyToolExecutor` 执行一个已选定的工具。工具名称由 Registry 用于查找执行器，因此执行器只接收上下文和参数：
```go
type LegacyToolExecutor interface {
    Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error)
}
```
我们使用 `json.RawMessage` 作为参数和返回值类型，以便工具实现可以自由解析和生成 JSON，而不受具体结构的限制。

`RegisteredTool` 把模型可见的定义和实际执行器组合为一个注册单元：
```go
type RegisteredTool struct {
    Definition ToolDefinition
    Executor   LegacyToolExecutor
}
```

`LegacyToolRegistry` 以工具名为键，使用单一 `map[string]RegisteredTool` 管理注册单元：
```go
type LegacyToolRegistry struct {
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
`Model.Generate` 是既有 Agent 和录制装饰器使用的同步契约。SDK 的 `Run.ModelCall` 接受 `ModelExecutor`，可用 `ModelExecutorFunc(model.Generate)` 适配已有实现。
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

示例 Agent 逐轮生成消息。工具执行前先检查剩余轮次，以免执行后没有下一次模型调用可以读取结果。

```mermaid
flowchart TD
    A["Agent.Run 校验配置并建立消息历史"] --> B["检查 Context，构造 ModelRequest"]
    B --> C["Model.Generate"]
    C --> D{"检查 Assistant 消息与 FinishReason"}
    D -->|stop 且无工具| E["返回最终消息"]
    D -->|tool_calls 且仅一项| F{"还有下一轮吗"}
    D -->|响应不符合约束| G["返回对应错误"]
    F -->|否| H["ErrMaxModelCall"]
    F -->|是| I["LegacyToolRegistry 执行工具"]
    I -->|结果为合法 JSON| J["追加助手消息和带 ToolCallID 的工具消息"]
    J --> B
    X["Eino Context 中的 Run 和模型键"] --> Y["ChatModel"] --> Z["携带 ModelCallRef 的消息"] --> W["ToolsNode"]
```

## Eino 如何延续同一次调用

[独立适配模块](../../integrations/eino/README.md)把 Graph 中的模型和工具节点接入 SDK。应用在图外创建并结束 Run，用 `ContextWithRun` 让节点共享它。每轮调用前用 `ContextWithModelInvocationKey` 设置稳定的分支和轮次键。重试或进入下一轮时，需要区分新的调用与同一次历史匹配。

[NewChatModel](../../integrations/eino/model.go) 将消息和工具定义转为 SDK 请求。响应携带当前 Run 产生的 `ModelCallRef`。流式消费时要保留末段的引用信息，合并消息时若只拼接正文，后续节点就无法证明声明来自哪一次模型调用。Replay 会生成新引用，不能把录制时序列化的旧引用交给当前 Run。

[NewToolsNode](../../integrations/eino/tool_node.go) 构造时固定同步 InvokableTool 列表。`ToolsFromRegistry` 可把 SDK 工具与原生工具放在同一节点。取节点的 `ToolInfos()` 交给模型的 `WithTools`，使可声明和可执行的工具一致。Registry 增补工具后要重建节点并重新绑定。并发完成时按声明 ID 关联结果，完成先后不决定调用身份。

当前适配支持文本、标准函数工具、基础 Usage 和可往返转换的 Schema。无法无损转换的选项和消息会报错。详见[接入限制](../../integrations/eino/docs/limitations.md)和[工具接线](../../integrations/eino/docs/tool-integration.md)。

本层的单工具约束来自 `demoagent` 的循环。M3.2 的 Agent 可以自行并发执行一条响应中的多项声明。每个 goroutine 传入同一份 `ModelCallRef` 和各自的 `ToolCall`，等待全部执行结束后，再用各声明的 ID 对应工具消息。`ToolExecutionResult.CallID` 用于查找执行事件，回填消息时仍使用模型给出的 `ToolCall.ID`。

`Agent.Run` 控制一轮模型生成怎样衔接到下一轮。它维护消息历史，在模型要求使用工具时调用 Registry，并把工具结果加入后续请求。让 `examples/demo` 在构造 `Agent` 时提供 Model 和工具执行器，三种运行模式就可以沿用同一套请求生成规则。模型调用在哪一层被执行、录制或重放，由注入的实现决定。 [Agent 实现](../../internal/demoagent/agent.go) · [模式装配](../../examples/demo/main.go)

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
    registry *agentscope.LegacyToolRegistry // 已注册工具集合（只读提供定义并按名执行）
    config   AgentConfig              // 当前 Agent 运行配置
}

func NewAgent(model agentscope.Model, registry *agentscope.LegacyToolRegistry, config AgentConfig) *Agent
func (a *Agent) Run(ctx context.Context, input string) (agentscope.Message, error)
```

`NewAgent` 保存传入的依赖和执行参数，参数校验发生在 `Run`。每轮模型请求从当前消息历史、模型名、生成参数和工具定义组成。Registry 存在时，`Definitions()` 返回独立且按工具名排序的定义，使同一组工具在不同模式下保持相同顺序。整次运行共享 Context，正值 `Timeout` 从调用方 Context 派生期限，循环也会在发起下一次模型请求前检查取消。`MaxModelCall` 为零时采用十次的默认上限。API Key 属于组装后的 Client，执行配置只传递模型调用需要的参数。

模型响应必须来自 `assistant`。`stop` 且没有工具调用时，该消息即为最终响应。`tool_calls` 允许一次工具调用，随后将 Assistant 消息及工具结果留在历史中。后者使用 `RoleTool`，并以 `ToolCallID` 指回对应的调用。工具结果需要是合法 JSON 才会进入历史。最后一次模型生成仍要求调用工具时，循环在执行工具前返回 `ErrMaxModelCall`，因为执行该调用之后已没有可消费结果的模型轮次。

调用方可以按失败位置用 `errors.Is` 识别错误。

| 位置 | 对应错误 |
| --- | --- |
| 运行入口 | 缺少 Model 或 Context 分别返回 `ErrNoModel`、`ErrNilContext`。负数次数和负数超时由 `ErrInvalidMaxModelCall`、`ErrInvalidTimeout` 标识。 |
| 模型生成及响应 | 模型失败包装为 `ErrModelGeneration`，保留底层错误链。角色异常返回 `ErrInvalidModelRole`。`stop` 带调用返回 `ErrPendingToolCalls`，`length` 和未知完成原因分别返回 `ErrModelMaxLength`、`ErrUnsupportedFinishReason`。 |
| 工具调度 | 缺少调用、多条调用、缺少 Registry 或调用 ID，分别由 `ErrMissingToolCalls`、`ErrMultipleToolCalls`、`ErrNoToolRegistry`、`ErrMissingToolCallID` 标识。用尽模型次数返回 `ErrMaxModelCall`。 |
| 工具执行 | 执行失败包装为 `ErrToolExecution`。返回值无法作为 JSON 时，返回 `ErrInvalidToolResult`。 |

各分支的检查顺序和包装行为由 `Run` 实现。 [循环及异常分支](../../internal/demoagent/agent.go)

# 第三层：Model Provider 层（`provider/deepseek/`）

同步与流式入口共用请求转换。同步入口一次返回完整响应，流式入口把逐帧读取和跨帧组装分别交给 Adapter 和 SDK。

```mermaid
flowchart TD
    A["ModelRequest"] --> B["Adapter 转换 DeepSeek 请求"]
    B -->|Call 或 Generate| C["发送非流式请求"]
    B -->|GenerateStream| D["发送流式请求"]
    C --> E["校验响应并转换 Choice"]
    E --> F["ModelResponse"]
    D --> G["ModelStream.Recv 读取 SSE 帧"]
    G -->|内容、工具片段或用量| H["Chunk 交给 SDK 组装"]
    H --> G
    G -->|收到结束标记并读到 EOF| I["检查完整响应"]
    I --> F
    G -->|提前断开| J["返回读取错误"]
```

## 同步与流式适配

```go
func (a *Adapter) Call(ctx context.Context, req agentscope.ModelRequest) (agentscope.ModelResponse, error)
func (a *Adapter) GenerateStream(ctx context.Context, req agentscope.ModelRequest) (agentscope.ModelStream, error)
```

`Call` 委托给 `Generate`。同一 Adapter 可交给 Demo、`Run.ModelCall` 或 `Run.StreamModelCall`。流式入口复用请求转换，设置 `Stream = true` 后发送。非 2xx 响应按上限读取错误体。握手成功后由流持有响应体，`Close` 只关闭一次。 [流式实现](../../provider/deepseek/stream.go) · [HTTP 客户端](../../provider/deepseek/client.go)

| SSE 输入 | Adapter 交给 SDK 的结果 |
| --- | --- |
| 连续 `data:` 行 | 按行拼接，同一帧在空行处分隔。数据超过限制返回 `ErrResponseTooLarge`。HTTP 200 内的错误帧也走 API 错误解析。 |
| 正常增量 | 只接收一个下标为 0 的 Choice，也允许无 Choice 的 Usage 帧。每个工具增量必须带 Index。缺少索引或帧结构不合法返回 `ErrInvalidResponse`。 |
| 参数先发空串，随后发对象片段 | 初始空串不产生默认对象。到 FinishReason 或 `[DONE]` 时，仅对显式传过参数且始终为空串的工具补 `{}`。从未发送参数的工具留给组装器检查。 |
| `[DONE]` 或连接中断 | 有待补参数时先交付最后一块，再返回 `io.EOF`。连接在结束标记之前耗尽会返回 `io.ErrUnexpectedEOF`，此前已交付的内容仍可用于定位中断。 |

Provider 解释 SSE 帧，第一层组装器解释跨帧的调用关系。因此用其他 Provider 接入时，只要实现 `ModelStream` 即可复用相同的组装与录制逻辑。 [帧解析测试](../../provider/deepseek/stream_test.go)

## 内部协议 DTO（`provider/deepseek/types.go`）

Client 按 DeepSeek 协议收发，Adapter 负责和领域结构转换。请求侧的 `deepSeekRequest` 由 `deepSeekThinking`、`deepSeekMessage`、`deepSeekTool` 与 `deepSeekFunction` 等结构组成。请求及响应使用 `deepSeekToolCall`、`deepSeekCallFunction` 表达工具调用，响应再由 `deepSeekResponse`、`deepSeekChoice` 和 `deepSeekUsage` 保存选择和用量。把这些协议细节留在包内，可以让录制与重放共同使用 `agentscope.ModelRequest` 和 `agentscope.ModelResponse`。 [协议 DTO](../../provider/deepseek/types.go)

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

目标地址、认证头和响应读取上限在同一个 Client 中检查。复制调用方的 `http.Client` 后设置重定向策略，可以让当前请求在重定向处停止，同时保留原 Client 的设置。`io.LimitReader` 多允许一个字节，让 `createChatCompletion` 在解码前就能区分正好达到上限和超限。

`APIError` 同时承载两种用途。人读诊断可以看到替换过 API Key 的 Provider 字段，Recorder 则通过 `SemanticError` 取得固定的 Kind 和基于状态码的 Code。后者不随 Provider 的错误文案变化，因此更适合作为 Replay 与 Diff 的比较依据。 [Client 与 APIError](../../provider/deepseek/client.go)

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
| `toDeepSeekResponse` | 要求只有一个 Assistant 选项。拒绝意外的 `ToolCallID` 和非空 `reasoning_content`。按 `FinishReason` 校验工具调用是否出现，将 `function.arguments` 校验为 JSON 对象。响应带 Usage 时映射其 Token 字段。 |

示例 Agent 的 `Generate` 路径请求非流式响应并关闭 Thinking。`stop` 和 `length` 应随无待处理调用的消息返回，`tool_calls` 至少要有一个调用。Provider 侧若返回多个工具调用，协议层可以识别这条响应，随后由第二层按 demo Agent 的单工具规则处理。协议本身存在冲突时，错误在转换阶段返回，录制装饰器会像记录其他模型调用错误一样保存它。 [请求与响应转换](../../provider/deepseek/adapter.go)

# 第四层：Recording 录制层（`recording/`）

录制有两个入口。原有 Demo 由装饰器包住模型和工具，SDK 由 Run 统一提交事件。两条路径都在 Started 写入成功后才调用执行器。

```mermaid
flowchart TD
    A["录制入口"] -->|SDK Run| B["提交调用 Started"]
    B -->|确认写入| C["执行模型或工具"]
    B -->|明确失败| D["释放预留身份"]
    C -->|流式| E["每块先写入，再组装并交付"]
    E -->|读到终态| F["提交调用 Finished"]
    C -->|同步结束或失败| F
    F --> G["释放活动操作"]
    G -->|全部收尾后| H["Run.Finish 提交运行结果"]
    A -->|Demo| R["RecordRun"]
    R --> M["RecordingModel 与工具装饰器"]
    M --> S["recording.Recorder"]
    R -->|运行开始与结束| S
```

## SDK 的事件契约与提交顺序

```go
type Recorder interface {
    Append(context.Context, ExecutionEvent) error
}
type SnapshotReader interface {
    Snapshot(context.Context, string) ([]ExecutionEvent, error)
}
type ExecutionEvent struct {
    EventID  string
    RunID    string
    CallID   string
    Sequence uint64
    At       time.Time
    Kind     string
    Payload  []byte
}
```

这三个类型位于 `agentscope` 包。Run 负责生成事件，存储只需确认一次 Append 的结果。下文 `recording.Recorder` 的装饰器和状态机仍服务原有 Demo。 [事件契约](../../agentscope/event.go) · [提交实现](../../agentscope/commit.go) · [载荷定义与校验](../../agentscope/replay_session.go)

| Kind | Payload 的 Go 类型与用途 |
| --- | --- |
| `run_started` / `run_finished` | `RunOptions` / `RunOutcome`。两者属于整个 Run，CallID 为空。 |
| `model_call_started` | `callStart` 保存模型身份、Request 和 Stream。相同请求改用流式调用会改变开始事件。 |
| `model_stream_chunk` | 每个 Chunk 独立占用一个 Sequence。按 CallID 归组后，保留该流的接收顺序。 |
| `model_call_finished` | `callEnd` 通过事件的 CallID 关联开始记录，模型终态的 Identity 保持零值。成功时保存响应，另用 `[][]byte` 保存各工具参数的原始字节，避免 JSON 再编码改变空白。调用失败时保存 Failure。 |
| `tool_call_started` | `callStart` 保存工具身份、Name 和原始 Arguments。来源为 `model` 时关联模型调用与声明，来源为 `direct` 时记录工具键。 |
| `tool_call_finished` | `callEnd` 保存身份和 ToolResult 或 Failure。工具返回业务错误仍有 Result，执行器返回 Go error 才进入执行失败路径。 |

同一 Run 内，提交器持锁分配 EventID、UTC 时间和从 1 开始的 Sequence。只有 Append 返回 nil 才推进序号。锁覆盖写入与确认过程，模型推理和工具执行可以并行。不同 Run 可同时进入 Recorder。

* **明确未写入。** Started 写入失败时取消本次登记并释放预留身份，执行器尚未运行。Started 已确认后，即使执行或 Finished 写入失败，该身份也已使用。调用方不能据此断定工具未产生副作用。
* **提交结果未知。** 收到 `ErrCommitUnknown` 后，提交器脱离原 Context 的取消信号，设置 10 秒期限，用完全相同的事件再确认一次。若仍未知，当前 Run 后续提交直接返回保存的错误，防止把可能已落库的序号分给另一事件。
* **错误定位。** 用 `errors.As` 取出 `*agentscope.SDKError`，通过 Operation、Stage、RunID 和 CallID 区分开始录制、模型执行、接收、增量写入、响应组装、工具执行和收尾。`errors.Is` 可检查 Kind 与底层 Cause。历史失败通过 `recordedFailure` 保存 Stage、Kind、Code。重放时 `canceled`、`timeout`、`closed`、`protocol`、`recording` 分别恢复为取消、超时、提前关闭、模型协议和录制错误。其余失败以实现 `SemanticError` 的记录返回，原始错误文本不在这三个字段中。

## 总体框架与装配边界

录制分为 Run 和单次调用两个作用域。`RecordRun` 在语义上包住整个 `Agent.Run`，负责记下运行何时开始、以何种输出或错误结束。模型请求和工具参数在实际调用处才齐备，分别交给 `RecordingModel` 与 `RecordingToolExecutor`。两种装饰器实现原有的 Model、LegacyToolExecutor 接口，因此组装时替换依赖即可启用录制，Agent 的调度逻辑仍留在第二层。

Demo 的 Recorder 可以是在进程内存中保存事件的 `InMemoryRecorder`，也可以是第五层的 MySQL 实现。两种实现都要满足调用前确认 Started 的顺序。进程退出后仍需取用记录时，`examples/demo` 的录制模式使用 MySQL。相同的事件结构随后可由 Replay 适配器读取，重放调用由历史记录提供结果。

## 调用事件与完整交互

`Started` 在调用前保存输入、`CallID` 和开始时间。`Finished` 在调用后保存结果或错误，并带着相同的 `CallID`。采用两条追加事件，使失败录制仍可区分完全没有记录到的调用和已经开始但缺少结果的调用。Recorder 分配事件序号并检查同一 Run 中的调用配对与 ID 重用。`NewSession` 在建立重放会话时重新核对事件顺序和结构，以免错误记录进入游标。

### 写入失败的语义

调用及其记录的顺序决定了失败时系统还知道什么。Started 若写入失败，装饰器直接返回，底层模型或工具还没有执行。Finished 若写入失败，底层操作可能已经产生外部效果，装饰器此时拒绝交付结果，Agent 会收到错误。Run 结束事件采用同样的交付规则，即使 Agent 已生成回答，也要等 `FinishRun` 成功后再由 `RecordRun` 返回。

这样，业务调用失败仍可以形成一份完整录制。数据库故障则可能留下已开始却没有结果的调用，甚至使 Run 行仍显示运行中。排查时需要同时看运行状态、录制状态和实际存在的事件。 [模型装饰器](../../recording/model.go) · [工具装饰器](../../recording/tool.go) · [运行协调](../../recording/recorder.go)

## Run 与两种状态

`RunStatus` 回答 Agent 最终以什么结果退出。运行从 `running` 进入 `succeeded` 或 `failed`，录制错误导致 Agent 提前退出时也可以形成失败的运行结果。`RecordingStatus` 回答历史是否已经完整持久化，从 `pending` 进入 `complete` 或 `failed`。因此 Provider 报错且所有历史都已写入时，Run 可以是 `failed`，录制却是 `complete`。`pending` 表示录制完整性尚未确认。当前状态转换从初始状态进入终态，失败录制没有恢复流程。

```go
// Run 保存一次执行的元数据、结果和录制状态。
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

如果只有录制错误导致循环退出，最终化会把 Run 标记为失败，并把原因放进 `RecordingError`，`Error` 仍为空。若底层调用和录制都失败，`Error` 保留独立的执行原因，两类错误可以同时写入。Run 最终化本身未能提交时，调用方收到录制错误，数据库可能仍保留此前状态。 [状态与结果最终化](../../recording/run.go)

`Config` 由组装层按 Agent 的配置契约生成，Recorder 负责保存这份 JSON。示例入口的 `buildDemoAgentConfig` 同时构造运行时的 `AgentConfig` 和可序列化的 `demoAgentSnapshot`，所以重放时可以从相同字段判断这次组装是否符合历史运行。下面的示例采用当前 JSON 字段名，模型名和系统提示随配置而变。API Key、HTTP Client 和数据库连接由组装层管理。 [示例配置构造](../../examples/demo/main.go)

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

实际 Go 错误可以被包装，也可能来自某个 Provider 的私有类型。持久化时只需能稳定地说明失败语义，因此 `SemanticError` 提供可序列化的分类与代码，Recorder 从错误链提取这两个值。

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

第一层列出了各个 `ErrorKind` 常量。例如 DeepSeek `APIError` 提供 `provider` 和 `deepseek.http.<status>`，Recorder 可以通过接口提取它们。组装层也可以为第三方错误提供相同的接口。落盘的数据由 `RecordedError` 表示。

```go
type RecordedError struct {
    Kind    agentscope.ErrorKind `json:"kind"`
    Code    string               `json:"code,omitempty"`
    Message string               `json:"message"`
}

func RecordError(err error) *RecordedError
```

`RecordError` 对 nil 返回 nil，其他错误按顺序识别 `WriteError`、标准 Context 取消和超时，再检查 `SemanticError`。这使一个由录制错误和业务错误组成的联合错误，在整体分类时优先反映录制失败。普通错误或空 Kind 归入 `unknown`，`Run.Error` 则在最终化时单独提取实际执行原因。

`Message` 保存固定诊断文本，语义比较读取 `Kind` 与 `Code`。所以自定义 `ErrorCode()` 需要稳定且避免携带秘密。Replay 以 `RecordedCallError` 恢复相同的语义字段，并实现 `Is` 来匹配标准 Context 错误。这个表示只复现被记录的失败类型和代码。 [错误记录](../../recording/error.go) · [历史错误恢复](../../replay/error.go)

## Recorder 的写入与读取契约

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
| `RecordingToolExecutor` | `NewRecordingToolExecutor(name, executor, recorder, runID)` | 包装一个工具执行器；拒绝空名称或首尾有空格的名称及 Run ID。每个已注册工具分别包装，再交给 `LegacyToolRegistry`。 |
| `RecordingToolExecutor` | `Execute(ctx, arguments)` | 先写 `ToolCallStarted`，再执行工具，最后写 `ToolCallFinished`；Finished 写入失败时不交付工具结果。 |
| `RecordRun` | `RecordRun(ctx, recorder, run, execute)` | 在 `execute` 前调用 `StartRun`，执行后调用 `FinishRun`；RunFinished 写入失败时隐藏成功输出并返回 `WriteError`。 |

每次调用由装饰器生成 `CallID`，记录进入和退出边界的时间。Context 取消本身也是要录下的执行结果，因此收尾使用 `context.WithoutCancel` 保留值，再用 `defaultFinalizeTimeout` 附加十秒期限。这让已取消的调用仍有机会写出 Finished，也限制了收尾等待。若底层执行与收尾写入同时失败，模型、工具和 `RecordRun` 都用 `errors.Join` 保存两条错误链。 [运行协调](../../recording/recorder.go)

## 源码入口与测试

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

录制测试利用假模型和假工具直接观测调用次数，并把 Started 或 Finished 的写入切换为失败。这样可以分别核对底层操作是否发生、结果是否交付，以及联合错误中是否保留了两个原因。 [录制测试](../../recording/recording_test.go)

# 第五层：持久化存储层（`internal/storage/mysql/` & `storage/mysql/migrations/`）

两套存储沿用同一连接池，各自维护 Run 行和事件表。SDK 的写入事务还负责确认同一事件的重试。

```mermaid
flowchart TD
    A["MySQL Recorder"] -->|旧接口| B["runs 与 execution_events"]
    A -->|SDK 方法| C["SDKStore.Append"]
    C --> D["事务内锁定 sdk_runs 行"]
    D --> E{"检查序号和运行状态"}
    E -->|已有序号| F["核对 sdk_events 中的完整事件"]
    F -->|完全相同| G["确认原提交"]
    F -->|内容不同| H["ErrRecordingIntegrity"]
    E -->|跳号或结束后追加| H
    E -->|下一序号且仍可写| I["插入 sdk_events 并更新 sdk_runs"]
    I --> J["提交事务"]
    J -->|提交结果未知| K["提交器用同一事件再确认一次"]
    X["storage/mysql.Store"] --> C
```

## 公共 Store 和连接池归属

应用导入 [storage/mysql](../../storage/mysql/store.go)。同一个 Store 实现 `agentscope.Recorder` 和 `SnapshotReader`。下面的 `Recorder.SDK()` 属于仓库内部的事务实现。

| 构造方式 | 连接池由谁管理 | 关闭顺序 |
| --- | --- | --- |
| `mysql.New(db)` | 应用借出已有池 | 等 Run 完成，关闭 Scope，再关闭 Store，最后由应用关闭池 |
| `mysql.Open(ctx, dsn)` | Store 创建并验证自己的池 | 关闭 Scope 后关闭 Store，由 Store 释放池 |

`Store.Close` 等待进行中的操作结束，关闭后访问返回 `ErrClosed`。建表由部署方显式执行 `MigrateUp`。[迁移源](../../storage/mysql/migrations/)保留 001–003。应用回退时保留 003 的表，执行 down 会丢失 SDK 历史。

## SDK 的独立表与事务

`(*mysql.Recorder).SDK()` 返回复用连接池的 `*SDKStore`。部署 SDK 存储时需应用 [003_sdk.up.sql](../../storage/mysql/migrations/003_sdk.up.sql)。[回滚脚本](../../storage/mysql/migrations/003_sdk.down.sql) 对应这两张表。原有 Run 查询沿用本层后文的表结构。

| 表 | 约束与内容 |
| --- | --- |
| `sdk_runs` | `run_id` 为主键。options 保存开始载荷，last_sequence 保存已确认的末序号，outcome 在结束前为 NULL。 |
| `sdk_events` | 主键为 `(run_id, seq)`，另有 `(run_id, event_id)` 唯一约束。event_data 以 LONGBLOB 保存完整事件的 JSON 编码。删除父行时级联删除事件。 |

`Append` 校验单条事件，再开启事务。开始事件先确保父行存在。各次写入用 `SELECT … FOR UPDATE` 锁定该 Run。若序号已经存在，读取旧事件并调用 `recording.SameSDKEvent`，完全相同的重试可以直接确认。新事件必须紧接末序号且 Run 尚未结束。插入事件、更新末序号和写入结束载荷在同一事务内完成。若 Commit 返回错误，调用方按第四层的未知提交协议确认。 [SDKStore](../../internal/storage/mysql/sdk_store.go)

`Snapshot` 按 seq 排序联表读取，逐条核对行键和事件中的序号、EventID，并将首尾载荷与 options、outcome 对照。事件数必须等于 last_sequence，最后再做整段历史校验。查不到事件时返回 `recording.ErrRunNotFound`。

MySQL Recorder 要保证 Run 行与其事件描述的是同一次写入状态。写入端以 Run 行锁分配序号并提交关联更新，读取端用一次只读事务取得 Run 及事件，再校验它们是否一致。存储实现仍使用第四层的 `Recorder`、`Run` 和 `ExecutionEvent`。数据库连接池由组装层提供，Recorder 可以供 Agent 录制，也可以作为已有记录的读取端。 [Run 存储](../../internal/storage/mysql/run_store.go) · [快照读取](../../internal/storage/mysql/snapshot.go)

## Run 与事件的存储

`runs` 保存运行元数据、两类状态、结果以及最后一次确认的事件序号。`execution_events` 用追加写入保存各个执行事实，查询可以根据 `run_id` 和 `sequence` 还原一次执行。`event_id`、`run_id`、`sequence`、`kind`、`call_id`、`at` 以关系型列保存，便于排序、关联和校验。每种调用的专用内容保存在 `payload`，因此模型和工具事件可以共用同一张表。

MySQL 的 JSON 列会规范化值。`payload_bytes` 保存序列化后的原始字节，让 Replay 读取数字字面量，也让写入确认检查提交前后是否为同一份载荷。公共时间按 UTC 微秒存储，序号仍然是决定事件顺序的字段。表的两个唯一键分别约束事件身份和 Run 内的位置。

```sql
UNIQUE KEY uq_event_id (event_id),
UNIQUE KEY uq_run_sequence (run_id, sequence)
```

同一个 `event_id` 可以用于识别一次调用内部的重试，`(run_id, sequence)` 则防止两次写入占据同一个历史位置。命中任一约束后，仍需对照完整事件内容。 [初始表结构](../../storage/mysql/migrations/001_recording.up.sql)

### 写入与事务边界

事务围绕一次可核实的变更划分。`StartRun` 一起插入 Run 和第一个事件。`Append` 先锁定 Run，确认录制可追加并分配序号，再把事件与 `last_sequence` 一并提交。每次调用之间释放事务，模型和工具的执行时间因此不会占用数据库行锁。

`FinishRun` 在同一事务内判定是否还有未闭合调用、写入最终 Run 并追加结束事件。读者会用最终状态及输出核对结束事件，所以两份数据必须一起提交。客户端若在提交时断开，确认流程会查回这次写入的结束事件，再判断终态是否已经与事件一同持久化。 [Run 最终化](../../internal/storage/mysql/run_store.go) · [事件写入](../../internal/storage/mysql/event_store.go)

### 单次调用内部重试与提交确认

方法调用内部的每次尝试都应该指向同一次逻辑写入。网络错误既可能发生在提交前，也可能发生在提交后、客户端收到应答以前。首次得到固化事件后，后续尝试因此沿用 `event_id`、`sequence` 和载荷字节。若核实到相同事件，即可确认本次写入已经完成。若有待确认的写入却始终核实不到，返回值保留 `ErrUnconfirmed`，让调用方知道提交结果仍未确定。

### 唯一键冲突与幂等性

MySQL 的重复键错误本身只说明某项约束已经命中。`verifyEvent` 根据两项约束找出已有记录，再比较身份、位置、调用属性和载荷。以下结果分别代表可确认成功、真实冲突和仍待确认的写入。

| 情况 | 处理 |
| --- | --- |
| 两项唯一约束均无冲突 | 插入新事件。 |
| `event_id` 相同，序号及完整内容也相同 | 认定本次逻辑事件已经写入。 |
| `event_id` 相同，但 `sequence` 或其他事件内容不同 | 返回幂等冲突。 |
| `event_id` 不同，但 `(run_id, sequence)` 相同 | 返回顺序位置冲突。 |
| 提交结果不确定，且暂时无法读取核实 | 保留不确定性并返回错误，不报告成功。 |

### 独立调用之间的重试边界

单次 `Append` 返回后，固化事件也随该次调用结束。再次传入同一个 `ExecutionEvent` 会建立新的写入上下文。`ErrUnconfirmed` 因此需要结合已存的 Run 与事件追查。若后续要支持跨调用或跨进程恢复，需要为原逻辑写入保存能跨尝试复用的事件身份和原序号。该持久化契约仍待设计。 [事件写入与核实](../../internal/storage/mysql/event_store.go)

### 运行与验证

`examples/demo -mode=record` 从环境变量或项目根目录的 `.env` 读取 `AGENTSCOPE_MYSQL_DSN`，连接 MySQL 8.0 后通过 `MigrateUp` 应用内嵌迁移。`golang-migrate` 使用 `schema_migrations` 管理版本，对应回滚入口为 `MigrateDown`。Run 成功建档后输出的 ID 可传给 `go run ./examples/demo -mode=replay -run-id=<RunID>`，重放时按只读路径取回历史。

`go test -count=1 ./internal/storage/mysql` 包含迁移、持久化读取、冲突和最终化边界的测试。其中真实 MySQL 用例由 `AGENTSCOPE_MYSQL_TEST_DSN` 启用，并要求专用的空测试库。 [迁移入口](../../internal/storage/mysql/migrate.go) · [存储测试](../../internal/storage/mysql/recorder_test.go)


## 已实现的 MySQL 持久化类型与方法

### 错误哨兵

```go
var (
    ErrEventConflict    = errors.New("event ID already exists with different content")
    ErrSequenceConflict = errors.New("event sequence is occupied by another event")
    ErrUnconfirmed      = errors.New("event write could not be confirmed")
)
```

调用方可用 `errors.Is` 区分已确认的冲突与仍未确定的提交结果。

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

`packEvent` 先调用 `ExecutionEvent.Validate`，再检查 `CallID` 是否能放入 255 字节的列。载荷序列化成功后生成 16 字节随机 ID，并把时间转换成 UTC 微秒。得到的 `storedEvent` 已经具备写入和后续核实所需的全部字段。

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
| `Snapshot` | `(ctx, runID) (recording.Snapshot, error)` | 在只读 `REPEATABLE READ` 事务中按序读取 Run 和全部事件，校验后返回快照。 |

#### 共享确认重试流程（`writeConfirmed`）

```go
func (r *Recorder) writeConfirmed(ctx context.Context, attempt func() (*storedEvent, error)) error
```

`StartRun`、`Append` 和 `FinishRun` 共用 `writeConfirmed`，每次调用最多尝试三次。命中可能已经提交的分支时，会核实已固化事件。

```text
writeConfirmed(ctx, attempt)
    ├─ 最多 3 次循环
    │   ├─ fixed, err := attempt()   // startOnce / appendOnce / finishOnce
    │   ├─ 成功 → 返回 nil
    │   ├─ fixed != nil 且 (网络错误 / 唯一键冲突 / ErrSequenceConflict)
    │   │   └─ verifyEvent(ctx, fixed)
    │   │       ├─ 找到且完全一致 → 返回 nil（确认已提交）
    │   │       ├─ ErrEventConflict / ErrSequenceConflict → 中止并返回冲突错误
    │   │       └─ 未找到或核实出错 → 记录 ErrUnconfirmed
    │   └─ 写入或核实遇到可重试网络错误，且 Context 有效 → 再试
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

`Append` 用去除原取消信号并另设两秒期限的 Context 调用 `markFailed`。条件更新只作用于仍为 `pending` 且尚未结束的 Run，以免改变已经最终化的记录。`COALESCE` 保留已有录制原因。如果标记操作也失败，`Append` 用 `errors.Join` 把该错误与原写入错误一同返回。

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

MySQL 读取层先核对 `LastSequence`，再由 `Snapshot.Validate` 验证领域结构。共享校验的完整规则见第八层。结构有效的失败或未完成录制仍会原样返回，供 Inspect、Diff 和 Evaluator 使用。Evaluator 的同源验收使用的是这一读取路径。 [MySQL 读取](../../internal/storage/mysql/snapshot.go) · [领域校验](../../recording/snapshot.go)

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
storage/mysql/migrations/migrations.go                — //go:embed *.sql
storage/mysql/migrations/001_recording.up.sql         — 001 正向建表迁移
storage/mysql/migrations/001_recording.down.sql       — 001 回滚删表迁移
storage/mysql/migrations/002_run_query.up.sql          — 002 增加 Run 列表索引
storage/mysql/migrations/002_run_query.down.sql        — 002 删除 Run 列表索引
```

# 第六层：Replay 重放层（`replay/`）

重放前先确定历史数据的类型。SDK 按逻辑身份查找调用，Demo 用 Session 游标核对顺序。

```mermaid
flowchart TD
    A["SDK SnapshotReader"] --> B["indexHistory 校验并按身份建索引"]
    B --> C["按模型键、工具键或来源声明查找"]
    C --> D{"开始载荷匹配且有终态吗"}
    D -->|否| E["报告不匹配或缺失终态，保留消费机会"]
    D -->|是| F{"本次 Run 已占用该身份吗"}
    F -->|是| G["ErrReplayAlreadyConsumed"]
    F -->|否| H["占用身份，恢复结果、增量或失败"]
    I["Demo 历史快照"] --> J["NewSession 校验录制"]
    J --> K["ReplayRun 按游标核对调用"]
    K --> L["核对运行结果与游标耗尽"]
```

## SDK 按调用身份重放

假设 Agent 并发请求两份计划，输入相同，键分别为 `plan-a` 和 `plan-b`。录制时 A 先开始，B 先完成。重放时 B 可以先发起，仍会取到 B 的结果。Sequence 保留写入顺序，CallID 连接同一次执行的事件，逻辑身份负责跨 Run 找到对应调用。后文 `replay.Session` 的顺序游标仍用于原有 Demo。

| 调用路径 | `identity` 选择历史记录的依据 | 找到后还要核对 |
| --- | --- | --- |
| ModelCall、StreamModelCall | 模型键，两种入口共用 | 编码后的 Request 和 Stream 标记 |
| ExecuteToolDirect | `ToolCallOriginDirect` 与工具键 | Name 和原始 Arguments |
| ExecuteTool | `ToolCallOriginModel`、历史模型 CallID 与声明 ID | 当前引用的归属、成功响应中的声明以及工具开始载荷 |

重放的模型调用有新的 CallID。Run 在保存模型结果时保留它与历史调用的关系。Agent 只传入当前 Run 返回的引用，SDK 据此找到历史来源。即使两次模型响应都声明了 `call_1`，工具调用也可以按来源区分。 [模型调用](../../agentscope/model_call.go) · [工具来源](../../agentscope/tool_call.go)

### 从事件序列建立索引

`ValidateEvent` 检查单条事件，`ValidateEvents(runID, events)` 与 Replay 使用同一套 `indexHistory` 逻辑。反序列化后重新编码并对照载荷字节，检查字段是否缺失、重复或多出。 [历史校验](../../agentscope/replay_session.go)

1. 首条须为 `run_started`。RunID 一致，序号从 1 连续递增，时间非零，EventID 唯一。若存在 `run_finished`，它必须在末尾。第一遍按 Started 建立 CallID 表和身份表，检查后续事件是否有来源。逻辑身份重复时，错误同时匹配 `ErrReplayIntegrity` 和 `ErrReplayAmbiguous`。
2. 第二遍按原顺序归入增量和终态。增量只能出现在流式调用结束前，Finished 的类型和身份必须匹配且只能出现一次。模型来源的工具在 Started 处就要能找到已成功结束的来源模型及原始声明。中间允许穿插其他调用。
3. `startCall` 在占用身份前检查历史。找不到身份或开始载荷不同返回 `ErrReplayMismatch`。部分录制可以通过建索引，但访问缺少 Finished 的调用返回 `ErrRecordingIntegrity`。这两类失败均不消耗匹配机会，其他完整调用仍可使用。
4. 同一 Replay Run 再次匹配已占用的调用返回 `ErrReplayAlreadyConsumed`。Live 和 Record 的重复身份分别按模型或工具返回 `ErrModelInvocationAlreadyUsed`、`ErrToolInvocationAlreadyUsed`。另启 Replay Run 会有独立的消费状态。

Replay 不执行真实模型或工具。流式调用逐块重走组装过程，核对最终结果或恢复已录制的失败。本次主动 Close 或 Context 取消也可以提前结束读取。`Run.Finish` 检查本次活动操作和结果，不要求消费所有历史调用，也不会比较两次 RunOutcome。要断言完整轨迹相同，单凭 Finish 成功还不够。

严格重放要核对的是当前 Agent 发出的调用能否逐个对应历史事件。`OpenSession` 或 `OpenFileSession` 先取得可重放的记录。随后 `ReplayModel`、`ReplayToolExecutor` 共享会话游标，每收到一条请求就匹配下一对历史事件。输入、配置、运行结果和事件耗尽由 `ReplayRun` 统一核验。 [M1 装配设计](./M1设计草案.md) · [M2 文件契约](./M2设计草案.md)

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

重放中的错误分属于两个调用方。运行协调层接收 `ReplayError`，根据 Run ID、Sequence 和可用的字段差异追查哪项重放契约失败。Agent 接收 `RecordedCallError`，继续沿它处理模型或工具错误的原路径执行。曾经发生过的取消和超时也能用 `errors.Is` 识别，因此历史失败可以得到与成功结果同样严格的核验。 [重放错误类型](../../replay/error.go)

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
| `NewSession` | 在内存中核对 `RecordingComplete`、`RecordingError == nil` 和 `LastSequence == len(events)`。随后验证首尾事件的时间与结果、事件所属 Run、连续的 Sequence 和各事件载荷，并要求中间调用由相邻的 Started/Finished 配成一对且 CallID 不重复。全部通过后才复制 Run 和事件来构造会话。 |
| `Run` | 返回 `s.run` 的深拷贝副本，防止外部修改会话元数据。 |
| `NextEvent` | 只读返回 `events[cursor]` 的深拷贝副本，不推进游标；游标已耗尽时返回 `ErrKindUnexpectedCall`。 |
| `NextCallFinished` | 校验当前游标处为 `callID` 对应的 `Started` 事件且下一条为配对的 `Finished` 事件，只读返回 `Finished` 副本，不推进游标。 |
| `ConsumeCall` | 调用内部校验确认 `callID` 与当前游标处的 `Started`/`Finished` 事件对匹配后，将 `cursor` 推进 `2`。 |
| `ConsumeRunStarted` | 确认 `cursor == 0` 且当前事件为 `EventRunStarted`，将 `cursor` 推进 `1`。 |
| `ConsumeRunFinished` | 确认当前事件为 `EventRunFinished`（若不是则转交 `VerifyExhausted` 报告剩余事件），将 `cursor` 推进 `1`。 |
| `VerifyExhausted` | 检查 `cursor == len(events)`；若有未消费事件，返回 `ErrKindUnconsumedEvents`，指明剩余数量与下一条事件的 `Sequence` 和 `Kind`。 |

`Session` 保留原始事件序列和当前位置，使 Run 边界也能纳入耗尽检查。事件以及可变载荷在构造时复制，探测接口返回副本。只有输入匹配并确认对应 Finished 后，`ConsumeCall` 才推进两个位置。这样的顺序使一次偏离仍可定位到未被消费的 Started。Run 的开始、结束各消费一个位置，由协调层负责调用。 [会话及游标](../../replay/session.go) · [运行协调](../../replay/runner.go)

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
| `decodeJSON` / `matchJSON` | 调用 `internal/jsonvalue.Parse`、`Equal` 和 `Summary`，区分可选字段缺省、显式 `null` 和非法 JSON，并在首处不匹配时返回安全摘要。 |

Replay 按固定顺序查找首个不匹配字段，便于将当前调用精确定位到历史请求。M2.2 抽取了 JSON 解析、相等判断与摘要函数，匹配器继续使用 `UseNumber` 保存字面量。对象键序和格式空白不影响相等，数组顺序以及 `1`、`1.0` 这样的数字字面量仍须一致，大整数也无需转换成浮点值。

M2.3 收紧共享解析器。每层 JSON 对象都要求键唯一，例如 `"id"` 与 `"\u0069d"` 在同一对象中会被识别为重复键。Replay 在比较该字段时返回 `Mismatch`，无效的一侧摘要为 `invalid JSON`。即使两侧都包含相同的重复键也无法匹配。 [匹配实现](../../replay/matcher.go) · [重复键回归测试](../../replay/matcher_test.go)

`Mismatch` 给调用方的是字段位置及两侧的安全摘要。即使原 JSON 键本身包含业务信息，日志仍只会看到固定路径及值的根类型、长度或项数。 [Replay Matcher](../../replay/matcher.go) · [共享 JSON 工具](../../internal/jsonvalue/value.go)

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

var _ agentscope.LegacyToolExecutor = (*ReplayToolExecutor)(nil)

func NewReplayToolExecutor(name string, session *Session) (*ReplayToolExecutor, error)
func (t *ReplayToolExecutor) Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error)
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `NewReplayModel` | 校验 `session != nil` 并返回实现 `agentscope.Model` 的 `*ReplayModel`（为空时返回 `ErrKindInvalidRecording`）。 |
| `ReplayModel.Generate` | 检查 `m != nil`，通过 `session.nextCallStarted(ctx, EventModelCallStarted)` 探测下一条预期模型开始事件；调用 `MatchModelRequest` 比对请求（不匹配时直接返回 `*ReplayError` 且不推进游标）；匹配后通过 `session.consumeCallResult(ctx, started.CallID)` 消费事件对并返还 `*finished.ModelOutput` 或 `*RecordedCallError`。 |
| `NewReplayToolExecutor` | 校验 `session != nil` 且 `name` 非空无首尾空格，返回实现 `agentscope.LegacyToolExecutor` 的 `*ReplayToolExecutor`。 |
| `ReplayToolExecutor.Execute` | 检查 `t != nil`，通过 `session.nextCallStarted(ctx, EventToolCallStarted)` 探测下一条预期工具开始事件；调用 `MatchToolCall` 比对 `ToolName` 与 `Arguments`；匹配后通过 `session.consumeCallResult(ctx, started.CallID)` 消费事件对并返回 `finished.ToolOutput` 或 `*RecordedCallError`。 |

模型与工具都从 `nextCallStarted` 取得下一条历史调用，因而能统一处理游标耗尽、Context 取消或调用种类不符。两者只在具体字段匹配上有所区别。匹配成功才调用 `consumeCallResult`，随后同一个实现负责消费事件、取出 Finished 和还原已录下的错误。如果模型原本应生成，但 Agent 提前发起工具调用，这个共用边界会在当前 Sequence 报出调用种类偏离。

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

`ConfigComparer` 由调用方提供，因为运行配置的含义属于具体 Agent。协调层参数校验通过后，先直接比较输入，再调用 `compareConfig`。这样，输入或配置走偏时，游标仍在 Run 的开始位置。

调用 `execute` 后若能从错误链取出 `*ReplayError`，立即返回该错误，以免最终结果校验掩盖原来的偏离。对于普通执行错误，`verifyOutcome` 按历史状态核对输出或 Kind、Code，再要求结束事件被正常消费且游标耗尽。如果成功重现了一次历史失败，`ReplayRun` 返回的外层错误为 nil，历史执行错误留在 `ReplayResult.AgentErr`。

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

var _ agentscope.LegacyToolExecutor = (*TripwireToolExecutor)(nil)

func (t *TripwireToolExecutor) Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error)
```

| 方法/函数 | 职责与实现说明 |
| --- | --- |
| `TripwireRoundTripper.RoundTrip` | 遵守 `http.RoundTripper` 契约，若 `req != nil && req.Body != nil` 则在不读取内容的前提下关闭请求体；随后立即返回 `*ReplayError{Kind: ErrKindTripwire}`，确保零网络请求发出。 |
| `TripwireToolExecutor.Execute` | 立即返回 `*ReplayError{Kind: ErrKindTripwire}`（附带工具名诊断），阻断对真实工具逻辑的调用。 |
| `tripwireError` | 构造带可选目标名称的 `*ReplayError{Kind: ErrKindTripwire}`；`RoundTrip` 与 `Execute` 均安全处理 `nil` 接收者与空 `Target`/`Name`。 |

Tripwire 放在真实调用的入口，能把组装错误暴露在外部操作发生之前。即使代码误用 DeepSeek Adapter，只要 Client 接收的是 Tripwire transport，HTTP 请求就会在发出前失败。守卫遵守 RoundTripper 对请求体的关闭要求，诊断只使用配置好的目标名。工具侧以相同方式在调用真实工具逻辑之前返回 `ErrKindTripwire`。 [守卫实现](../../replay/tripwire.go)

### 文件 Replay 入口（`replay/file.go`）

```go
type SnapshotLoader interface {
    Load(context.Context, io.Reader) (snapshotfile.LoadedSnapshot, error)
}

func OpenFileSession(ctx context.Context, loader SnapshotLoader, src io.Reader) (*Session, error)
```

调用方持有 `io.Reader` 并负责打开和关闭文件。`OpenFileSession` 要求 Context、Loader、Reader 都存在，加载错误直接传回。加载成功后检查格式，再把 Run 和事件交给与存储来源共用的 `NewSession`。Diagnostic Export 有独立的来源格式，以免已脱敏或截断的值被作为重放输入。 [文件会话](../../replay/file.go)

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


# 第七层：示例入口与工具（`examples/demo/` & `internal/demotools/`）

三种模式共享 Agent 配置和商品工具定义。装配阶段决定模型与工具的调用结果来自真实执行还是历史记录。

```mermaid
flowchart TD
    A["examples/demo 解析参数"] --> B{"运行模式"}
    B -->|live| C["DeepSeek 与商品工具"]
    B -->|record 默认| D["连接 MySQL 并执行迁移"]
    D --> E["RecordRun 与录制装饰器"]
    B -->|replay| F["按 Run ID 读取历史快照"]
    F --> G["校验配置，装配 Replay 模型与工具"]
    C --> H["执行 demoagent 循环"]
    E --> H
    G --> H
    H --> I["按模式输出回答、Run ID 或诊断"]
    X["examples/custom-agent"] --> Y["Record 写入 v2 文件"] --> Z["Replay 调整工具顺序"]
```

## 用两轮调用核对重放身份

[custom-agent](../../examples/custom-agent/) 使用本地执行器。先观察最小生命周期，再录下两轮模型调用，最后改变工具调度顺序。以下命令从仓库根目录运行。

```sh
go run ./examples/custom-agent -lifecycle
go run ./examples/custom-agent -record baseline.json
go run ./examples/custom-agent -registry -reverse -record candidate.json
go run ./examples/custom-agent -replay baseline.json -reverse
go run ./cmd/agentscope diff sdk-snapshot baseline.json sdk-snapshot candidate.json --json
```

录制文件采用排他创建，复跑时请换新文件名。第二份录制改用 Registry，让右侧工具先结束。重放第一份文件时应看到 `answer=1,4 frames=3 model_exec=0 tool_exec=0`，即保留回答与帧数，两个执行器的实际调用次数都为零。

最小路径只有 Run 起止两个事件。完整示例的两次模型调用和两次工具调用各贡献一对起止事件，另有三个流式帧，加上 Run 起止共 13 个事件。反序重放时，工具仍归属于同一个来源模型和各自的声明。第十一层解释如何区分顺序变化与结果变化。

`examples/demo` 仍为 `demoagent` 装配旧版模型和工具装饰器。要查看 SDK 的集成测试，可从 [TestSDKAgent](../../test/integration/sdk_test.go) 跟踪 Live、Record 和 Replay。测试在同一声明上发起八次并发执行，检查只有一次成功，并单独验证改写参数空白会触发 `ErrToolCallMismatch`。同文件的 `TestSDKInterleaved` 与 `TestSDKStreamFailureReplay` 分别覆盖交错事件和流式失败重放。

`examples/demo` 提供可实际运行的装配示例。默认录制模式把模型名、系统提示和执行参数编码成 `demoAgentSnapshot`，作为 Run 配置写入数据库。之后用同一配置路径构造 Replay Agent，先比较历史配置，再匹配模型与工具调用。实际与历史之间的差别可以在进入 Agent 循环前或首次异常调用处被发现。 [示例入口](../../examples/demo/main.go) · [重放协调](../../replay/runner.go)

### 示例工具（`internal/demotools/product.go`）

```go
func ProductTools() []agentscope.RegisteredTool
```

`ProductTools` 为每次组装返回新的工具定义和执行器。两种工具从相同的静态目录读取 `P1001`、`P1002`，`get_product_info` 返回名称、价格与币种，`get_inventory` 返回可用数量，结果都携带商品 ID。它们共享参数校验，要求单个 JSON 对象、符合工具定义的字段和已知的非空 `product_id`。工具结果能直接作为下一轮 Agent 请求里的工具消息。 [商品工具](../../internal/demotools/product.go)

### 三模式入口与配置（`examples/demo/main.go`）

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
| `runReplay` | 通过只读快照路径为 `-run-id` 打开 `Session`。省略位置输入时使用历史 `Run.Input`。使用 Replay 模型和工具核对配置、请求与结果，成功复现历史失败时输出该失败的诊断。 |

`live` 需要模型凭证才能获得真实响应。`record` 还要连接数据库并执行迁移。`replay` 依赖历史存储和相同的 Agent 组装规则，模型、工具的调用结果由 Session 提供。CLI 要求的环境变量随这些依赖而变。 [模式与配置](../../examples/demo/main.go)


# 第八层：只读快照与 Run 查询（`recording/` & `runquery/`）

列表查询返回摘要。读取完整运行时，调用方按所需的快照类型选择接口。

```mermaid
flowchart TD
    A["读取需求"] -->|查询列表| B["RunFilter 与可选 RunCursor"]
    B --> C["MySQL ListRuns"]
    C --> D["RunPage 中的摘要与下一页游标"]
    A -->|读取旧版 Run| E["内存或 MySQL Recorder.Snapshot"]
    E --> F["recording.Snapshot"]
    F --> G["Inspect、文件导出或顺序重放"]
    A -->|读取 SDK 历史| H["SDKMemory 或 SDKStore"]
    H --> I["Snapshot 按 Run ID 读取并校验事件"]
    I --> J["ExecutionEvent 序列"]
    J --> K["SDK Replay 或 2.0.0 文件导出"]
    J --> X["ReadEvents"] --> Y["EventView 序列"]
```

## 读取 SDK 历史的两种粒度

新项目可用 [memory.New](../../storage/memory/store.go) 创建进程内存储，或使用第五层的 MySQL Store。`Snapshot(ctx, id)` 取得原始事件。需要查单帧、失败阶段或声明来源时，调用 [agentscope.ReadEvents](../../agentscope/event_view.go)。需要跨事件合并调用时，直接使用第十层的 `trace.FromEvents`。[storage/query](../../storage/query/query.go) 保留 v1 列表查询，不能用它枚举 SDK 历史。

`ReadEvents(runID, events)` 先用 `indexHistory` 校验整段输入，再按原序返回独立的 `[]EventView`。调用过程中不要并发修改输入。校验通过只说明已有记录符合历史约束，是否收到了所有结束事件另行判断。

| 视图字段 | 读取方式 |
| --- | --- |
| EventID、RunID、CallID、Kind、Sequence、At | 用 Sequence 定位事件，用 CallID 关联调用内的开始、帧和结束 |
| Options、Outcome | 分别在 Run 开始和结束时读取 |
| ModelKey、Stream、Request、Chunk、Response | 按事件种类取请求、单个增量或最终响应 |
| Origin、ToolKey、SourceModelCallID、ToolCallID | 区分直接调用与模型声明，沿来源调用回查模型 |
| Name、Arguments、Result、Failure | 保留工具原始数据。EventFailure 提供 Stage、Kind 和 Code |

返回值包含未脱敏证据。需要展示时使用受保护的报告，避免把整个视图序列化到日志。

## SDK 只读历史与内存存储

`recording.InMemoryRecorder.SDK()` 返回 `*recording.SDKMemory`，同时实现第四层的 `agentscope.Recorder` 与 `agentscope.SnapshotReader`。多次获取的适配器共享原 Recorder 的锁和 SDK 事件集合。旧版 `recording.Snapshot` 及 Run 列表另行维护，因此按 ID 读 SDK 历史时应使用 `.SDK().Snapshot(ctx, id)`。 [内存实现](../../recording/sdk_memory.go)

`Append` 先校验单条事件。相同位置的重试须满足 `SameSDKEvent`，它比较三个 ID、Kind、时间、序号和载荷字节。新事件不能跳号、复用 EventID 或接在 Run 结束之后。入库前复制 Payload。`Snapshot` 在锁内复制事件切片，释放锁后校验整段历史并逐条复制 Payload。读取方可以修改自己的结果，下一次 Replay 仍读到原始字节。不存在的 Run 返回 `recording.ErrRunNotFound`。

第五层的 MySQL 适配器与第九层的文件读取器也可注入 `ScopeConfig.SnapshotReader`。指定来源时使用历史 Run 的 ID，当前 `run.ID()` 用于标识此次重放。

Run 列表和单次运行读取适合使用不同的接口。`runs` 只需要知道有哪些运行，并继续翻页。Inspect、导出、Replay、Diff 和 Evaluator 使用指定 Run 的元数据与有序事件。MySQL Recorder 可以同时满足 `RunLister` 和快照读取接口。文件 Loader 只打开一份已有历史，提供对应的 `LoadedSnapshot` 即可。 [共享快照](../../recording/snapshot.go) · [RunLister](../../runquery/query.go) · [文件 Loader](../../snapshotfile/v1_file.go)

## Snapshot、RunSummary 与错误（`recording/snapshot.go`）

```go
var ErrRunNotFound = errors.New("run not found")

// Snapshot 包含同一次读取的 Run 与按 Sequence 升序排列的事件。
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
| `running` | `FinishedAt`、`Output`、`Error` 均为 nil，末条事件不能是 `run_finished`。录制状态允许 `pending` 或 `failed`，可保留 `RecordingError`、已完成调用和未完成 Started。 |
| `succeeded` / `failed` | `FinishedAt` 非 nil、不得早于 `StartedAt`；最后一条为 `run_finished`，时间值与 `FinishedAt` 相等；录制状态为 `complete` 或 `failed`。`run_finished` 只能位于末尾。 |
| 结束结果 | `run_finished` 的 Output 与 Run.Output 相等；事件 Error 优先对应 Run.Error，若 Run 没有 Output 和 Error，则对应 Run.RecordingError。比较结果字段时不从 `Status` 推导错误内容。 |
| 调用配对 | Started 的 `CallID` 在整个 Run 中不得重用；Finished 必须找到此前尚未结束、类型一致的 Started；工具调用的 `ToolName` 也须一致。拒绝重复 Started、重复 Finished、先 Finished 后 Started 及错配。 |
| 录制完整性 | `RecordingComplete` 不允许留下未配对 Started；`RecordingPending` / `RecordingFailed` 可以保留未配对 Started，供 Inspect 显示中断位置。 |

Started 与 Finished 通过 `CallID` 配对，可以交错；`Snapshot.Validate()` 不要求它们相邻，也不要求事件时间随 Sequence 单调递增。读取结果只在上述结构成立时返回；错误用 `recording.ErrInvalidRecording` 包装，可由 `errors.Is` 识别。内存和 MySQL 读取层另核对 `Run.LastSequence == uint64(len(Events))`。文件格式不保存 `LastSequence`，导入时由事件数回填。

结构校验保留未完成的历史。比如工具已写下 Started，Inspect 可以展示其位置，Diff 可以比较已经观察到的参数，Evaluator 可以证明工具已被调用并检查入参。在 Replay 中，工具还必须返回一条已录制的结果或错误，所以更严格的完成状态与相邻配对要求放在 `NewSession`。该分工也允许 Inspect 读取按 CallID 可配对的交错事件。 [共享结构校验](../../recording/snapshot.go) · [Replay 会话校验](../../replay/session.go)

M2.3 在共享校验中拒绝运行中的 Run 携带最终 Output 或执行 Error，错误仍包装为 `ErrInvalidRecording`。MySQL、内存读取与文件 Loader 共用该检查。运行过程中若先发生写入故障，已有的 `RecordingError` 仍保留，消费者据此判断录制缺口。 [Run 边界](../../recording/snapshot.go) · [Inspect 回归](../../inspect/trace_test.go)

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

Replay 的 `SnapshotReader` 与 Diff CLI 的内部 `snapshotReader` 都只声明 `Snapshot(context.Context, string) (recording.Snapshot, error)`。Go 按方法集检查接口，MySQL Recorder 和内存 Recorder 可以直接满足签名。文件来源已经由调用方打开，它用 `Loader.Load(ctx, reader)` 返回内容和格式。文件入口 `OpenFileSession` 接受 `SnapshotLoader`，因此可按文件来源检查格式，随后进入同一个 `NewSession`。 [存储读取实现](../../internal/storage/mysql/snapshot.go) · [Replay 读取接口](../../replay/session.go) · [文件 Replay](../../replay/file.go) · [Diff 来源接口](../../cmd/agentscope/diff.go)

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

SQL 的时间范围是左闭右开。MySQL 的 `DATETIME(6)` 只保存微秒，如果 API 传入比某个微秒位置晚一纳秒的下界，最近的合法匹配时间要从下一个微秒开始。上界也向上取整，随后用严格小于，使相同微秒粒度的候选时间得到原判断结果。`CeilMicrosecond` 先转换到 UTC 再做取整，而游标直接使用本页最后一条记录从库中读回的时间。 [筛选与时间转换](../../runquery/query.go) · [分页查询](../../internal/storage/mysql/list_runs.go)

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

查询读取 `Limit + 1` 条，有额外条目即可生成下一页游标。游标须指向本页已返回的最后一条；若取额外条目，下一页的严格比较会跳过它。后续调用沿用原筛选条件，以 `started_at` 和 `id` 共同确定下一段顺序。并发写入仍可能改变后续请求能读到的结果，多个页面各有自己的读取时点。

`storage/mysql/migrations/002_run_query.up.sql` 在 `runs(started_at, id)` 上建立 `idx_runs_started_at_id`，对应 Down 删除索引；`001_recording` 的表结构保持原状。当前实现只提供游标分页，未提供偏移量分页接口。

## 包位置

```text
recording/snapshot.go                  — Snapshot、Validate、RunSummary、ErrRunNotFound
recording/memory.go                    — InMemoryRecorder.Snapshot、独立副本与 LastSequence 核对
runquery/query.go                      — RunFilter、RunCursor、RunPage、RunLister、CeilMicrosecond
internal/storage/mysql/snapshot.go     — 一致性事务读取及存储专属校验
internal/storage/mysql/list_runs.go    — 摘要查询、筛选和游标分页
storage/mysql/migrations/002_run_query.up.sql        — Run 列表索引
storage/mysql/migrations/002_run_query.down.sql      — 删除 Run 列表索引
```

# 第九层：快照文件与展示保护（`snapshotfile/`）

导出时先按数据类型选择文件版本。两种 Replay 文件共用格式标识，加载和校验分别由对应版本的入口完成。

```mermaid
flowchart TD
    A["recording.Snapshot"] --> B["校验并映射 DTO"]
    B -->|Replay| C["检查凭据，命中则拒绝导出"]
    B -->|Diagnostic| D["保护凭据，按路径脱敏并截断"]
    C --> E["复验载荷并写入 1.0.0 Envelope"]
    D --> E
    E --> F["Loader 校验摘要与 DTO"]
    F --> G["LoadedSnapshot 可供 Inspect 使用"]
    G -->|仅 Replay 文件| H["NewSession 校验可重放性"]
    I["SDK 事件数组"] --> J["WriteSDKSnapshot 校验事件与凭据"]
    J --> K["写入 2.0.0 Envelope"]
    K --> L["LoadSDKSnapshot 核对摘要、编码和历史"]
    L --> M["SDKSnapshot 作为 Replay 来源"]
    M --> X["trace.FromEvents 读取分析证据"]
```

## SDK 快照文件 2.0.0

```go
const SDKSchemaVersion = "2.0.0"

func WriteSDKSnapshot(dst io.Writer, events []agentscope.ExecutionEvent, credentials ...string) error
func LoadSDKSnapshot(ctx context.Context, src io.Reader) (*SDKSnapshot, error)
func (s *SDKSnapshot) Snapshot(ctx context.Context, id string) ([]agentscope.ExecutionEvent, error)
```

文件沿用 `ReplaySnapshot` 格式标识，版本决定 Payload 的解释方式。1.0.0 保存旧版快照，2.0.0 保存非空的 ExecutionEvent 数组。事件内的 `[]byte` 由 Go JSON 编码为 Base64，能保留工具参数的原始字节。单改版本号无法转换这两套数据。 [SDK 文件实现](../../snapshotfile/v2_sdk.go)

**导出。** `WriteSDKSnapshot` 先校验历史，检查编码后的数组，再对各事件的 Payload 和工具开始事件的原始参数解码检查。一个凭据可能分布在多个 Chunk 中。导出器按 CallID 拼接文本，按 CallID 和工具 Index 拼接参数，对拼接结果再次检查。即使流中途失败，没有完整响应，这一步也会执行。命中敏感内容返回 `ErrCredentials`。整个文件受 16 MiB 上限约束。

**导入。** `LoadSDKSnapshot` 限长读取，检查格式与版本，按格式、版本和 Payload 核验 SHA-256。解析事件后重新编码整个 Envelope，与去掉首尾空白的输入逐字节比较。因此重新缩进文件也可能导致 `ErrInvalidFile`。随后调用 `ValidateEvents` 检查跨事件关系。`SDKSnapshot.Snapshot` 请求的 ID 必须与文件内 RunID 一致，否则返回 `ErrReplayIntegrity`。每次成功读取都复制事件及其载荷。

**下游范围。** `LoadSDKSnapshot` 读出的历史可交给 SDK 重放，也可经 `trace.FromEvents` 用于检查、同版比较、预算评估和回归。读取历史无需执行模型或工具。v2 只有 ReplaySnapshot 格式，下面的 Diagnostic Export 和路径脱敏规则适用于 v1。

把录制保存为文件时，需要保留来源和内容完整性。Replay Snapshot 带着原始业务值，可以用于重放或比较。Diagnostic Export 记录经脱敏和截断后留下的视图，用于离线检查。两种文件经过解码以后都包含 `recording.Snapshot`，所以 `LoadedSnapshot` 还要把 `Format` 和诊断处理记录一起交给消费方。这样，重放和 Diff 能明确识别可用于语义校验的来源。 [文件读写与来源标识](../../snapshotfile/v1_file.go) · [文件 Replay](../../replay/file.go) · [Diff 输入校验](../../diff/input.go)

## 文件标识、公共 Envelope 与 LoadedSnapshot（`snapshotfile/envelope.go`、`snapshotfile/v1_file.go`）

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

Envelope 的四项固定为 `format`、`schema_version`、`payload`、`integrity`。Replay Snapshot 的 Payload 包含 `run` 与 `events`，Diagnostic Export 还要求 `diagnostic`。Loader 把格式保留在 `LoadedSnapshot.Format`，诊断元数据只在对应格式中填入 `Diagnostic`。领域的 Run 与事件因此可以继续共用同一组类型。

M2 的 Loader 按精确版本 `1.0.0` 解释 Envelope，其他版本目前会返回错误。读取和写入都使用 `MaxFileBytes` 限制整份文件为 16 MiB，空白同样计入大小。读取多允许一个字节，用于识别输入是否已经超限。

### Payload DTO 边界（`snapshotfile/v1_dto.go`）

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

显式 DTO 转换把文件兼容性留在 `snapshotfile`。例如 `LastSequence` 可从文件中按序排列的事件重建，所以 `RunDTO` 无需额外保存它。导出时核对非零的领域序号与事件数量，导入时用数量回填，事件仍须从 `1` 连续递增。时间写为 UTC RFC3339Nano，读取带时区的 RFC3339 时间后按实际时间值比较。两个值即使使用不同的时区表示，也可落在同一事件边界。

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

## 严格解析（`snapshotfile/v1_strict.go`）

```go
type check func(json.RawMessage) error

func object(data json.RawMessage, required, optional string, nested map[string]check) (map[string]json.RawMessage, error)
func shape(required, optional string, nested map[string]check) check
func checkEvent(data json.RawMessage) error
func checkEventPayload(kind recording.EventKind, data json.RawMessage) error
```

文件形状用 Token 扫描显式检查。`object` 核对字段名的精确拼写、重复字段、必需字段和 `null` 的合法位置，然后才交给私有 DTO 解码。根对象之后的尾随数据会被拒绝。事件载荷即使以 RawMessage 接收，外层也要根据 Kind 校验，允许自由取值的是标明可保存业务 JSON 的字段。

DTO 解码负责文件形状与值的转换。随后 Snapshot 校验 Run 状态与事件之间的关系，例如时间、CallID 配对和最终结果是否一致。诊断元数据另行检查具体路径及其 Target。任何阶段发现错误，调用方都会收到错误而没有可供消费的 Snapshot。 [严格解析](../../snapshotfile/v1_strict.go) · [数据转换](../../snapshotfile/v1_dto.go) · [领域校验](../../recording/snapshot.go)

## Integrity 与导入导出顺序

摘要覆盖原始 Payload、格式和版本。前缀与长度字段使各部分在哈希输入中有确定边界，Loader 可以在将 Payload 解释为领域数据之前验证取得的字节。

```text
SHA256(D || L(F) || F || L(V) || V || L(P) || P)
D = UTF-8("agentscope.snapshot.integrity.v1")
F = UTF-8(format)
V = UTF-8(schema_version)
P = 文件中最终保存的 payload 原始 JSON 字节
L(x) = uint32 大端表示的 x 字节长度
```

域标识 `D` 为固定字节串，没有长度前缀。`integrity.algorithm` 固定为 `sha256`，`digest` 用 64 位小写十六进制字符保存。Diagnostic Export 使用处理完成且包含 `diagnostic` 的最终载荷作为输入。给 Payload 增加缩进就会改变摘要，即使解码后的业务值相等。摘要用来发现字节变化，若要验证作者身份还需要独立的认证机制。 [摘要实现](../../snapshotfile/envelope.go)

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

调用方可以分别识别大小超限的 `ErrFileTooLarge`、内容校验失败的 `ErrInvalidFile` 和发现凭证时的 `ErrCredentials`。Reader 的 I/O 错误沿用原错误链。Writer 在内存中准备完整 Envelope，所以前置校验失败时，目标还未收到字节。真正调用 `Write` 后，报错或短写可能已留下部分内容。CLI 因此把 Writer 接到同目录的临时文件，再负责提交最终路径。 [文件读写](../../snapshotfile/v1_file.go) · [文件提交](../../cmd/agentscope/export.go)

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
func DisplayText(text string, credentials ...string) string
```

`RedactionRule.Path` 是相对 Target 文档执行的 RFC 9535 JSONPath；首版允许的 Target 为 `run.config`、`run.input`、`run.output`、`model.request`、`model.response`、`tool.input`、`tool.output`。创建规则时检查 Target 和 JSONPath 语法，未知 Target 或无效 Path 返回错误。对重复的调用实例分别求值；多条规则选择同一具体路径时只处理并记录一次。`Truncate` 可选择默认范围以外的业务 JSON 文本。

诊断处理在从 Snapshot 编码出的副本上运行。先根据常见凭证键名、文本模式和 `Credentials` 中的显式值做保护。若敏感内容位于属性名，替换其值仍会暴露键名，因此这一情况返回 `ErrCredentials`。随后逐个处理自定义 JSONPath 命中的节点，再按默认范围和 `Truncate` 规则截断字符串。先保护再截断可以避免留下凭证片段。设置 `MaxTextBytes == 0` 只关闭可配置截断。

处理结束后记录实际命中的位置，重新验证 DTO、诊断路径以及 Run 与结束事件的一致性。若规则破坏结构或必要字段，Writer 返回错误。通过校验的诊断内容最终与 `diagnostic` 元数据一起编码，并对写入的字节计算摘要。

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

如果诊断文件要交给其他人，业务字段由调用方通过 JSONPath 明确选择。内置凭证保护按键名和值的模式识别，业务敏感字段往往需要依赖应用自身的语义。诊断元数据可以追查具体处理位置，原始文件则保留给需要读取真实业务值的路径。 [文件格式](../../snapshotfile/envelope.go) · [诊断处理](../../snapshotfile/protect.go)

M2.3 增加了 `DisplayText`，供 Evaluator 的报告标识、字段路径和 CLI 顶层错误使用。它先调用 `ProtectText` 处理整个标签，然后按 UTF-8 字符边界截断，带标记最多 4096 字节。这个上限独立于诊断导出的 `DiagnosticOptions.MaxTextBytes`，处理结果只用于展示。M2.4 将 Diff 报告标识从 `ProtectText` 切换为 `DisplayText`，并在回归 Case ID 和重放定位上使用同一展示函数。 [展示文本实现](../../snapshotfile/protect.go) · [Diff 报告](../../diff/compare.go) · [重放 Helper](../../agentscopetest/replay.go)

## 文件 Replay 入口与包位置

`replay.OpenFileSession` 在第六层已经给出签名。它先由 `SnapshotLoader.Load` 校验文件；只接受 `Format == ReplaySnapshot`，再调用 `NewSession` 检查 `RecordingComplete`、无 `RecordingError` 和相邻调用。Diagnostic Export 即使通过 Loader 校验，也会在格式检查处拒绝；格式正确但不完整的 Replay Snapshot 同样不能重放。文件的打开与关闭由调用方负责，Loader 不根据路径查询文件，也不将文件不存在映射成 `ErrRunNotFound`。

```text
snapshotfile/envelope.go  — 公共文件结构、摘要、大小限制与写出
snapshotfile/v1_file.go   — LoadedSnapshot、Loader、Replay 与诊断导出
snapshotfile/v2_sdk.go    — SDK 事件快照读写
snapshotfile/v1_dto.go     — Run、Event、Model、Tool、Error 等私有 DTO 与双向映射
snapshotfile/v1_strict.go  — Envelope、DTO 与事件 Payload 的递归严格解析
snapshotfile/protect.go — 凭证检查、JSONPath 规则、脱敏、截断及诊断元数据
replay/file.go          — SnapshotLoader、OpenFileSession 与格式检查
testdata/snapshots/snapshot-v1.json — 可离线加载的合成 Replay Snapshot
```

# 第十层：Trace 检查层（`inspect/`）

Inspect 把散落在事件序列里的调用信息放回同一个 Step。比如一个模型调用先开始，中间出现一对工具事件，最后模型调用才结束。`Build` 按 CallID 填入结束位置，按开始序号排列两项，因此读者可以同时看见调用结果和原来的交错顺序。尚未收到 Finished 时，已有 Started 仍构成可查的 `pending` Step。

`Trace` 保存 Run 与派生的有序 Step。`TraceSummary` 在读取时计算状态计数、耗时及 Token 覆盖，因此 Inspect 和 Diff 可以复用统计口径，存储继续保留原始事件。 [Trace 与 Step](../../inspect/trace.go) · [Summary](../../inspect/summary.go)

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
    X["ReadEvents"] --> Y["trace.FromEvents"] --> Z["Describe 生成 Timeline"]
    W["v1 Snapshot"] --> V["trace.FromSnapshot"] --> Z
```

## 从两代历史得到 trace.Trace

[统一投影](../../trace/projection.go)保留版本和原始位置。v1 用 `FromSnapshot` 保留旧 Run 信息，v2 用 `FromEvents` 经只读事件接口恢复调用。一个 Step 用 Start 和可缺失的 End 标记边界。流式帧按原序留在所属模型步骤内，各有自己的 Sequence。工具步骤可沿 SourceModelCallID 回到模型，DeclarationIndex 指向响应中的声明位置。

`Trace.Complete()` 要求有 Run 结束、所有已开始的步骤都已闭合，v1 还要求 RecordingStatus 完整。因此业务失败也可能拥有完整证据。反过来，看到某次模型成功也不足以推断整个 Run 已完成。

[Describe](../../analysis/inspect/sdk.go) 把原始轨迹转换成 Timeline。Call 的 Start、End、Source 和 Frames 使用源内序号。没有结束的调用显示 pending，工具业务错误显示 business_error，执行失败显示 failed 并保留可用的阶段。流没有最终响应时，先拼接帧文本再做凭据保护和截断，避免分散在相邻帧里的密钥漏检。调用方应传入已知凭据。

[UsageSummary](../../trace/usage.go) 用 Calls 保存每次模型调用的 Start、FinalAt、FrameAt 和 Conflict。有效终值进入 Confirmed。缺少有效终值时 Missing 增加，可信的单帧用量可计入 Observed。重复的 Usage 帧或帧与终值不同会留下冲突标记。负数、溢出等异常还会影响 Invalid。汇总覆盖状态分为 complete、partial 和 unavailable。第十三层用 Confirmed 判断是否已超限。

以下 `inspect.Trace` 和 `TraceSummary` 是 v1 的报告类型。[analysis/inspect](../../analysis/inspect/v1.go) 保留原有 Build 入口。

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
func (t Trace) Validate() error
func (s Step) Status() StepStatus
func (s Step) Duration() *time.Duration
```

每个 Step 对应一次已开始的模型或工具调用。Run 的两个边界事件保留在 Run 的时间和结果中。`ModelInput` 等模型字段与 `ToolName` 等工具字段随 Kind 取用，结束位置以指针表示是否观测到 Finished。

| 方法 | 职责与实现说明 |
| --- | --- |
| `Build` | 先调用 `snapshot.Validate()`；按事件顺序记录 Started，并以 `CallID` 找到对应的 Finished；Step 自然按 `StartedSequence` 排列。Run 与事件载荷以 `Clone()` 形成独立副本。 |
| `Trace.Validate() error` | 从 Step 还原事件位置并调用 `Snapshot.Validate()`，校验非零 `LastSequence`。Diff 与 Evaluator 共用这一入口，手工构造的 Trace 也需通过。 |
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

覆盖状态只从已经观测到的 Model Step 推导。至少一项有 Usage 且没有缺失时为 `complete`，有报告也有缺失时为 `partial`，其余为 `unavailable`，包括零模型调用。总数字段描述已报送的用量。因此录制失败的 Run 也可能具有完整的已观测 Token 覆盖。

Evaluator 需要同时检查录制状态和 Usage 覆盖，才能确认整个 Run 没有超出 Token 上限。它先检查 Prompt、Completion 和 Total 三项用量的非负性及累计溢出，再读取 `Trace.Summary()`。这项用量检查位于评估入口，`Summary()` 本身依然直接派生统计。 [轨迹摘要](../../inspect/summary.go) · [评估输入](../../evaluate/input.go)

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

`NewReport` 为展示先调用 `snapshotfile.Redact`，再从副本构造 Step、状态与 Summary。`SourceFormat` 标明文件类型，MySQL 来源时为空。`SourceDiagnostic` 保存原诊断文件已有的处理记录，`Presentation` 则说明本次检查过程中的处理。这样，即使对已经脱敏的文件再应用一套展示规则，读者仍能追查两次处理各自来自哪里。

CLI 文本和 JSON 都用同一份 Inspect Report，因此展示规则在选择输出格式之前已经确定。Diff 和 Evaluator 在原始 Trace 上比较业务值，生成报告时只保存字段路径与摘要。三个入口共用 `Build` 的调用配对规则。文件评估需要在调用 `Build` 前检查 `LoadedSnapshot.Format`，因为构造出的 Trace 只含 Run 和 Steps。 [Inspect 报告](../../inspect/report.go) · [Diff 来源装配](../../cmd/agentscope/diff.go) · [Eval 来源装配](../../cmd/agentscope/eval.go)

## 包位置

```text
inspect/trace.go      — Trace、Step、Status、Duration 与事件配对
inspect/summary.go    — TraceSummary 与 Token 用量覆盖
inspect/report.go     — StepReport、Report 与受保护的展示副本
inspect/validate.go   — 从 Trace 重建有序事件位置，复用 Snapshot 结构与生命周期校验
inspect/trace_test.go — 交错与未完成调用、时间、Usage 及展示保护测试
```

# 第十一层：轨迹比较层（`diff/`）

两次录制之间没有共享的调用 ID，序号也只能在各自的 Run 内定位。如果候选多执行了一次工具调用，直接用行号比较会让后续步骤成批错位。因此 `diff.Compare` 先找出两个执行序列中能对应的步骤，再核对输入、响应和已观测状态。出现录制缺口时，它还要判断哪些单侧步骤可以确认为增删，哪些只能说明对侧没有观察到。

v1 比较入口接收两份内存中的 `inspect.Trace`。文件和 MySQL 各自负责读取，由调用方转为统一的输入结构。这样，测试可以直接给出两条轨迹来验证对齐规则，CLI 的四种来源组合也可以共用同一套报告生成逻辑。 [比较入口](../../diff/compare.go) · [CLI 来源装配](../../cmd/agentscope/diff.go)

```mermaid
flowchart TD
    A["MySQL Recorder.Snapshot"] --> C["inspect.Build"]
    B["本地文件 Loader.Load"] --> C
    C --> D["Compare：校验基线与候选 Trace"]
    G["Go 调用方提供 Input"] --> D
    D --> E["按 Step Kind 与工具名对齐"]
    E --> F["准备 JSON、请求与消息历史"]
    F --> H["比较初始条件、Run 结果并收集录制完整性"]
    H --> I["沿配对路径比较 Steps、指标与单侧位置"]
    I --> J["DiffReport"]
    J --> K["CLI 文本或 JSON"]
    X["两条 v2 Trace"] --> Y["按调用身份建立索引"] --> Z["Align 返回 Pair 序列"]
```

## v2 如何区分调用身份和执行顺序

[Align](../../analysis/diff/sdk.go) 为两侧各建一份索引。Pair.Left 和 Right 保存各自的开始序号。模型按 ModelKey 配对，直接工具按 ToolKey 配对。声明工具先用 SourceModelCallID 在本侧找到父模型，再以父模型的 ModelKey 和 ToolCallID 跨侧配对。不同轮次复用同一个声明 ID 时，父模型键把它们分开。

| Match | 如何解读 |
| --- | --- |
| stable | 身份一致才比较 input、result、error、declaration_position 和 frames。工具参数和输出按字节比较，帧按数量及逐帧内容比较 |
| candidate | 声明 ID 改变时，若同一父模型下声明位置相同、名称和参数字节相符、两侧各自唯一且不占用稳定配对，可列为候选 |
| ambiguous | 上述名称和参数在声明中重复，无法确认对应项 |
| left_only、right_only | 只在一侧找到，需结合历史完整性解释 |
| unknown | 缺少可用键或输入版本不适用 |

例如两个工具先后开始，第二个先完成。只交换结束顺序不会触发 Reordered，它比较稳定配对在两侧开始序列中的下标。若模型最终文本相同但分帧不同，仍可报告 frames。候选配对不能证明相等，也不会改变 Replay 的消费状态。下文的 [Compare](../../analysis/diff/v1.go) 处理 v1。

## 比较入口与输入校验

```go
type Input struct {
    Trace  inspect.Trace
    Format snapshotfile.Format
}

type Options struct {
    Credentials []string
}

func Compare(baseline, candidate Input, options Options) (DiffReport, error)
```

### 从两个文件构造比较输入

`inspect.Build` 返回的 Trace 只有领域数据。文件格式取自 Loader，继续保存在 `diff.Input.Format`，供比较器判定输出能否代表原始录制。下面的示例接收两个已经打开的 Reader，底层文件仍由调用方管理。MySQL 同样通过 `inspect.Build` 构造 Trace，来源格式为空值。

```go
package comparison

import (
    "context"
    "fmt"
    "io"

    "github.com/resonaaaaa/AgentScope/diff"
    "github.com/resonaaaaa/AgentScope/inspect"
    "github.com/resonaaaaa/AgentScope/snapshotfile"
)

func CompareReplayFiles(ctx context.Context, baseline, candidate io.Reader, options diff.Options) (diff.DiffReport, error) {
    a, err := loadDiffInput(ctx, baseline)
    if err != nil {
        return diff.DiffReport{}, fmt.Errorf("baseline: %w", err)
    }
    b, err := loadDiffInput(ctx, candidate)
    if err != nil {
        return diff.DiffReport{}, fmt.Errorf("candidate: %w", err)
    }
    return diff.Compare(a, b, options)
}

func loadDiffInput(ctx context.Context, src io.Reader) (diff.Input, error) {
    loaded, err := (snapshotfile.Loader{}).Load(ctx, src)
    if err != nil {
        return diff.Input{}, err
    }
    trace, err := inspect.Build(loaded.Snapshot)
    if err != nil {
        return diff.Input{}, err
    }
    return diff.Input{Trace: trace, Format: loaded.Format}, nil
}
```

Loader 的错误发生在输入构造阶段，例如文件内容损坏时可通过 `errors.Is` 识别 `snapshotfile.ErrInvalidFile`。成功读出 Diagnostic Export 时，`Compare` 会根据保留下来的格式返回 `diff.ErrDiagnosticExport`。展示保护之后的内容已经不是历史原值，只有用原始 Replay Snapshot 才能比较字段语义。 [文件 Loader](../../snapshotfile/v1_file.go) · [Diff 输入校验](../../diff/input.go)

### 输入契约与错误

| 输入或错误 | 当前行为 |
| --- | --- |
| `Input.Format == ""` | 调用方声明为原始轨迹，CLI 的 MySQL `run` 来源走此路径。 |
| `snapshotfile.ReplaySnapshot` | CLI 使用 `Loader.Load` 校验格式、摘要和 DTO，再由 `inspect.Build` 生成 Trace。直接调用 Go API 时，`Format` 由调用方提供，`Compare` 只能校验传入的 Trace。 |
| `ErrDiagnosticExport` | 拒绝 `snapshotfile.DiagnosticExport`，提示改用 Replay Snapshot。 |
| `ErrInvalidTrace` | 拒绝未知来源格式、结构错误或领域字段非法的 Trace，可用 `errors.Is` 识别并按错误上下文定位基线或候选侧。|
| `ErrTooLarge` | Step 数或对齐矩阵超过实现上限，同样可用 `errors.Is` 识别。 |

CLI 一般从合法 Snapshot 生成 Trace，Go 调用方也能自行构造 Step。`Compare` 因此用 Run 边界和各步位置重建事件，再调用共享的 `Snapshot.Validate`。重建后的事件如果出现空洞、重复位置或载荷冲突，就可以按原有时序规则报错。比较器还有独立的领域字段预处理，供消息和模型设置等细粒度比较使用。 [输入校验](../../diff/input.go) · [Snapshot 校验](../../recording/snapshot.go)

### Trace 校验顺序（`diff/input.go`）

```go
func validateInput(input Input) error
func (t Trace) Validate() error // package inspect
func prepareTrace(t inspect.Trace) (preparedTrace, error)
```

输入阶段总是先处理基线。`validateInput` 检查格式和 Step 数，再调用 `inspect.Trace.Validate`。两边都通过结构校验才进行 Step 对齐。字段预处理发生在对齐之后，同样先基线、后候选。

`Trace.Validate` 根据 Run 开始、各 Step 开始、已观测的各 Step 结束和 Run 结束计算实际事件数量。Sequence `1` 是 `RunStarted`。若 `Run.FinishedAt` 存在，在尾部填入 `RunFinished`，使用已知的 Run 输出或执行错误，二者都缺失时读取录制错误。每条 Step 的开始位置必须严格递增且未被占用。已结束 Step 要求 `FinishedSequence` 大于开始序号且带 `FinishedAt`。未结束 Step 只允许保存开始事实，不能携带结束时间、响应、工具输出或错误。

事件位置填好后，共享校验检查连续序号、Run 边界、调用 ID、配对及 Kind 载荷。已标为 `complete` 的录制必须有全部 Finished。`LastSequence` 非零时也须与事件数一致，零值表示跳过这一项元数据对账。`prepareTrace` 进一步校验用于比较的工具定义参数、工具调用参数与业务 JSON，同时检查四种 Role、空值或已知 ToolChoice、三种 FinishReason，以及有限的 `Temperature` 和 `TopP`。

`Compare` 为基线和候选的输入错误加上对应侧的前缀，预处理错误也携带该信息。调用方可以用 `errors.Is` 判断 `diff.ErrInvalidTrace`，若错误来自共享结构校验，还能继续识别 `recording.ErrInvalidRecording`。单侧步数超限属于输入错误，Step 配对矩阵超限的上下文为 `steps:`，消息矩阵超限时则给出 `model messages:` 或 `model message history:`。这些资源错误均可识别为 `diff.ErrTooLarge`。任一阶段失败时返回零值报告。 [输入校验](../../diff/input.go) · [事件校验](../../recording/event.go) · [错误传播](../../diff/compare.go)

### 预处理类型与字段来源（`diff/input.go`）

输入校验仍在 [input.go](../../diff/input.go)。下文的字段准备和比较值分别见 [prepare.go](../../diff/prepare.go) 与 [value.go](../../diff/value.go)。


```go
// value 用于保存 JSON 值及其摘要，便于比较和报告。
type value struct {
    data    any   // data 是JSON解析后的Go值
    summary string  // summary 是可安全展示的摘要字符串
}

// message 保存可用于对齐的内容键及可报告的字段。
type message struct {
    key    string       // 唯一键，用于历史前缀和 LCS 比较
    fields map[string]value    // 字段映射，保存消息的各个字段及其值
}

// request 表示模型请求，包含设置、消息列表、前一个请求指针和可验证的前缀长度。
type request struct {
    settings   map[string]value     // settings 保存模型、生成参数和有序工具定义
    messages   []message    // messages 是模型消息列表
    before     *request     // before 指向同一 Trace 中上一条 Model 请求
    appendFrom int      // appendFrom 是可验证的前缀长度，历史被缩短或改写时为 -1
}

// preparedStep 表示预处理后的 Step，包含请求、响应、输入和输出。
type preparedStep struct {
    request       *request      // request 是模型请求，Tool Step 时为 nil
    response      map[string]value  // response 保存模型响应的字段及其值
    input, output value     // input 和 output 是工具 Step 的输入和输出 JSON 值
}

// preparedTrace 表示预处理后的 Trace，包含步骤列表、首条模型请求、Run 配置和输出。
type preparedTrace struct {
    steps  []preparedStep   // 处理后的步骤列表，保持与原始 Step 下标一致
    first  *request     // first 指向首条模型请求，Tool Step 时为 nil
    config value    // config 保存 Run 配置的 JSON 值
    output *message     // output 指向 Run 输出的模型消息，若无输出则为 nil
}

func businessJSON(data json.RawMessage) (value, error)
func prepareMessage(m agentscope.Message) (message, error)
func prepareRequest(m *agentscope.ModelRequest, before *request) (*request, error)
func prepareStep(s inspect.Step, previous *request) (preparedStep, error)
```

| 类型或函数 | 职责与实现说明 |
| --- | --- |
| `value` / `businessJSON` | 将实际比较值与报告摘要配对。`value.equal` 同时比较摘要及实际值，`label` 将空摘要显示为 `unset`。`businessJSON` 对非空 JSON 解析、规范化数字，再保存可安全展示的根摘要。 |
| `message` / `prepareMessage` | `fields` 用于生成字段差异。`key` 由带引号的 Role、Content、各 ToolCall 的 Name、参数是否存在以及规范化的参数 JSON 组成，用于历史前缀和 LCS 比较。 |
| `request` / `prepareRequest` | `settings` 保存模型、生成参数与有序工具定义。`before` 指向同一 Trace 中上一条 Model 请求。已有上一请求时，`appendFrom` 为可验证的前缀长度，历史被缩短或改写时为 `-1`。 |
| `preparedStep` / `prepareStep` | Tool Step 填入 JSON `input`、`output`。Model Step 填入 `request`，有 `ModelOutput` 时再展开响应字段。 |
| `preparedTrace` / `prepareTrace` | 维持预处理后 Step 与原始 Step 下标一致，保存首条模型请求、Run 配置和输出。扫描过程中更新各 Model 请求的 `before`，期间的 Tool Step 不改变这个指针。 |

### 共享 JSON 值比较（`internal/jsonvalue/`）

```go
func Parse(data []byte, optional bool) (any, bool)
func Equal(a, b any) bool
func Summary(value any) string
func NormalizeNumbers(value any) any
```

| 函数或比较点 | 行为 |
| --- | --- |
| `Parse` | 对可选的零长度输入返回包内 `unset` 标记。其余输入先用 `json.Valid` 验证为一个 JSON 值，再用 `UseNumber` 逐层读取，拒绝同一对象中解码后相同的键。显式 `null` 解码为 `nil`。 |
| `Equal` | 使用 `reflect.DeepEqual`。对象按键值比较，数组按元素顺序比较。原始的 `json.Number` 值按字面量比较。 |
| `NormalizeNumbers` | 递归更新新解析的 map 与 slice。非零数字去除无意义的前导零和尾随零，保留符号，并通过 `big.Int` 调整十进制指数。所有形式的零归一为 `0`。只处理指数本身，避免按指数展开一个巨大整数。 |
| `Summary` | 对象给字段数，数组给元素数，字符串给字节数。数字、布尔、空值和缺省值用固定标签。 |
| Diff 对缺省值的处理 | `businessJSON` 在 `RawMessage == nil` 时保留缺省值，非 nil 的零长度 JSON 返回错误。`null` 是合法的独立值，例如 nil 配置和显式 `null` 会产生 `run.config` 差异。 |
| Replay 对缺省值的处理 | `replay.decodeJSON` 把自身的 `optional` 传给 `Parse`。可选零长度值保留原有 `unset` 语义，匹配入口继续在首处偏离时返回 `Mismatch`。 |

Diff 比较两条历史中的业务值，数字的不同写法可能代表同一个输入。因此它在共享解析之后调用 `NormalizeNumbers`，例如 `{"n":9007199254740993,"items":[1,2]}` 与 `{"items":[1.000,2e0],"n":9007199254740993e0}` 会判为相等。交换数组元素或改变大整数末位，仍会产生差异。Replay 沿用第六层的字面量比较规则。模型采样参数已经以 `*float64`、`*int` 保存，Diff 直接比较这些有类型的值，nil 指针表示缺省。 [共享实现](../../internal/jsonvalue/value.go) · [Diff 数值与标识测试](../../diff/compare_test.go) · [Replay Matcher](../../replay/matcher.go)

## 分类、定位与报告类型

```go
type Classification string
// Classification 表示 Step 差异的分类。
const (
    Unchanged Classification = "unchanged"
    Modified  Classification = "modified"
    Added     Classification = "added"
    Removed   Classification = "removed"
)

// Source 表示报告中基线或候选的来源，包括 Run ID 和 Snapshot 文件格式。
type Source struct {
    RunID  string
    Format snapshotfile.Format
}

// StepLocation 表示 Step 在 Trace 中的位置信息。
type StepLocation struct {
    Kind             inspect.StepKind
    Status           inspect.StepStatus
    CallID           string
    ToolName         string
    StartedSequence  uint64
    FinishedSequence *uint64
    StartedAt        time.Time
    FinishedAt       *time.Time
}

// FieldChange 保存字段路径，以及两侧的安全摘要。
type FieldChange struct {
    Path      string    // JSONPath 相对 Target 文档的字段路径
    Baseline  string    // 基线摘要
    Candidate string    // 候选摘要
}

// StepDiff 表示两个 Trace 中对应 Step 的差异，包括分类、基线和候选定位，以及字段变化。
type StepDiff struct {
    Classification Classification
    Baseline       *StepLocation
    Candidate      *StepLocation
    Changes        []FieldChange
}

// IntegrityChange 表示录制完整性检查的变化，包括类型、侧别、字段变化或 Step 定位。
type IntegrityChange struct {
    Kind  string
    Side  string
    Field *FieldChange
    Step  *StepLocation
}

// DiffReport 表示两个 Trace 的整体差异报告，包括基线和候选来源、条件变化、Step 差异、Run 结果变化、录制完整性变化以及指标。
type DiffReport struct {
    Baseline                  Source
    Candidate                 Source
    ConditionChanges          []FieldChange
    StepDiffs                 []StepDiff
    RunResultChanges          []FieldChange
    RecordingIntegrityChanges []IntegrityChange
    Metrics                   Metrics
}

type Divergence struct {
    StepIndex *int
    RunResult bool
}

func (r DiffReport) FirstDivergence() *Divergence
func (r DiffReport) ChangeCount() int
```

`StepDiff` 的双侧定位对应配对步骤，`Added` 只提供候选定位，`Removed` 只提供基线定位。`StepLocation` 保留同一条轨迹内的 CallID、序号和时间，供回查录制。`FieldChange` 使用字段路径和类型、字节长度、项数或 `unset` 等摘要，原值不同的两侧可以显示相同摘要。M2.4 起，报告中的 Run ID、CallID 和工具名使用 `snapshotfile.DisplayText` 处理已知凭证模式和 `Options.Credentials` 提供的值，再施加 4096 字节的 UTF-8 展示上限。单次 Diff 和 Suite 内嵌 Diff 共用该处理。 [报告定义及 JSON 字段](../../diff/report.go) · [报告构造](../../diff/compare.go)

| Go 类型 | JSON 字段与缺省行为 |
| --- | --- |
| `Source` | `run_id` 始终输出。`format` 对原始 Run 省略，文件来源为 `agentscope.replay-snapshot`。来源中只带 Run 定位和格式。 |
| `StepLocation` | `kind`、`status`、`call_id`、`started_sequence`、`started_at` 始终输出。空 `tool_name` 省略，缺失的 `finished_sequence` 和 `finished_at` 省略。 |
| `StepDiff` | `classification` 始终输出。单侧分类省略另一侧定位。`changes` 只在有字段变化时出现，整步增删通过分类和定位表达。 |
| `FieldChange` | `path`、`baseline`、`candidate` 均为字符串。业务 JSON 值作为整体比较并给出根摘要，路径例如 `tool_input`，不会展开成业务键路径。 |
| `IntegrityChange` | `kind` 始终输出。按条目类型附 `side`、`field` 或 `step`。 |
| `DiffReport` | `baseline`、`candidate`、`condition_changes`、`step_diffs`、`run_result_changes`、`recording_integrity_changes`、`metrics`。`Compare` 初始化这些列表和 `metrics.steps`，成功但无条目时序列化为 `[]`。 |
| `Divergence` | 使用 `step_index` 或 `run_result`。Step 定位使用 `*int`，因此首步下标 `0` 也会输出。CLI 在没有分歧时输出 `"first_divergence":null`。 |

`ProtectText` 在发现显式提供的凭证子串或内置凭证模式时，把整个展示值替换为 `[REDACTED]`。Step 对齐、工具名比较、业务值比较均在原始输入上完成，即使两个工具名最终被替换为相同占位符，原始比较仍可发现其差异。字符串长度按 UTF-8 字节计，布尔、数字及 JSON 对象内的值均只给摘要。执行错误的 `Message` 不进入报告，Kind 和 Code 的变化也只显示摘要。 [凭证保护](../../snapshotfile/protect.go) · [字段及定位构造](../../diff/compare.go)

## Step 对齐与字段比较

如果两边都执行 `lookup`，候选仅改了参数，报告应能定位到 `tool_input`。因此用于配对的权重只看两步能否按调用种类对应，以及工具名是否相同。同类工具换名依然可以配对，随后由字段比较报告名称变化。按开始顺序做最长公共子序列（LCS），还允许比较器跳过中间增加或缺失的一个步骤，继续对齐后面的调用。

得分先比较总配对数，再比较同名工具的配对数。两项仍相同的情况下，取按 `(基线下标, 候选下标)` 排列的字典序最早路径，保证相同输入得到稳定的结果。配对之间遇到两侧各自的步骤时，报告固定先列基线侧。 [对齐实现](../../diff/align.go) · [Step 配对规则](../../diff/compare.go)

对齐成本与两侧长度的乘积有关，所以仅限制 Step 数还不够。每侧上限为 `4,000`，每次 Step 或消息矩阵上限为 `1,000,000` 个单元，包含边界行列。消息历史还可能重复构造矩阵，所有轮次合起来共用 `8,000,000` 个单元的预算。两侧各有 `1,000` 个 Step 时即需要 `1,002,001` 个单元，会在分配前返回 `ErrTooLarge`。 [资源限制](../../diff/align.go) · [消息预算](../../diff/messages.go)

### 加权 LCS（`diff/align.go`）

```go
type matchWeight uint8

const (
    noMatch matchWeight = iota
    regularMatch
    preferredMatch
)

type pair struct{ left, right int }
type score struct{ matches, preferred int32 }

func (s score) better(other score) bool
func align(left, right int, budget *int, weight func(int, int) matchWeight) ([]pair, error)
```

Kind 不同的 Step 权重为 `noMatch`，同名的工具 Step 为 `preferredMatch`，其他同 Kind 组合为 `regularMatch`。消息对齐只需要区分是否允许配对。`align` 从后往前为每个后缀计算得分，在跳过基线、跳过候选和配对之间保留最优结果。回溯时从靠前下标依次寻找能够维持最优得分的配对，选定后再从它的后面继续。任一边为空时直接返回，矩阵预算无需扣减。

测试中的基线序列有一个异名工具、两个同名工具，最后是一条模型调用。候选有一个同名工具与两条模型调用。配对 `[(1,0), (3,1)]` 先满足同名优先，再在两个同名工具中选择早的一个。其参数差异随后才使对应结果成为 `modified`，完整顺序为 `removed → modified → removed → unchanged → added`。 [算法实现](../../diff/align.go) · [确定性对齐测试](../../diff/compare_test.go)

### 字段路径与比较时机（`diff/compare.go`）

初始配置决定比较的起点，该层差异保存在 `ConditionChanges`。例如系统提示不同而执行过程一致，报告仍可以说明输入条件发生了变化。后续请求的设置只有在至少一侧相对自己的上一轮发生变化时才再次比较，这样持续存在的初始差异不会使每一轮执行都被标为修改。最终结果、录制状态与指标也有各自的观测和比较条件。

| 报告部分 | 比较内容与观测边界 |
| --- | --- |
| `ConditionChanges` | 比较 Run 输入、Agent 类型与版本及 JSON 配置。两侧均有首个可观测 Model Step 时，再比较模型名、生成参数、有序工具定义和初始消息。 |
| `StepDiffs` | 成对 Step 比较 `Step.Status()`。Model Step 比较本轮变化的请求设置、消息历史及可观察响应。Tool Step 比较工具名、输入及可观察输出。两侧均有 Finished 时才比较响应、输出和执行错误的 Kind/Code。 |
| `RunResultChanges` | 两侧均有 `FinishedAt` 时比较 Run 状态、输出消息和执行错误的 Kind/Code。录制错误由完整性报告负责。 |
| `RecordingIntegrityChanges` | `changed` 表示录制状态或录制错误 Kind/Code 不同。`tail_not_observed` 标记录制未完成的一侧，`unpaired_call` 指向该侧仍为 `pending` 的调用，`not_observed` 表示该侧缺少对方的尾部步骤，定位指向实际观察到的步骤。 |
| `Metrics` | 保存两侧 Run 耗时与 Token 覆盖摘要，并列出耗时或 Usage 有差异的成对步骤。 |

| 字段路径 | 比较规则 |
| --- | --- |
| `run.input`、`run.agent_type`、`run.agent_version`、`run.config` | 依此顺序比较。前三项直接比较字符串，Config 用 JSON 语义。 |
| `model_input.model`、`model_input.parameters.*` | 参数包括 `temperature`、`top_p`、`max_tokens` 和 `tool_choice`。两侧首个请求的差异进入条件。后续配对中，至少一侧的字段相对该侧上一条 Model 请求有变化时才比较两侧当前值。两侧当前值相等时不产生差异。 |
| `model_input.tools.length`、`model_input.tools[i].{name,description,parameters}` | 按工具定义切片的顺序和下标比较。工具定义的 `parameters` 使用 JSON 语义。 |
| `model_input.messages[i]` 及其下级路径 | 整条增删只给消息路径。替换时比较 `role`、`content`、`tool_calls.length`、`tool_calls[j].name` 与 `tool_calls[j].arguments`，结合消息历史决定报告下标。 |
| `status`、`tool_name`、`tool_input`、`tool_output` | `status` 来自 `Step.Status()`。Tool Step 按名称、JSON 输入顺序比较，有完成事实时才比较 JSON 输出。 |
| `model_output.finish_reason`、`model_output.message.*` | Model 响应用与请求消息相同的业务字段拆分，保留 Response 的 Role 和 FinishReason 变化。Usage 进入指标。 |
| `error.kind`、`error.code`、`run.error.kind`、`run.error.code` | 调用错误和 Run 执行错误分别按 Kind、Code 比较，缺失一侧的摘要为 `unset`。 |
| `run.status`、`run.output`、`run.output.*` | 两侧有 Run 结束事实时比较。两边都有输出，按 Message 字段比较。有且仅有一侧输出时，报告 `run.output` 的 `message` 和 `unset`。 |
| `run.recording_status`、`run.recording_error.kind`、`run.recording_error.code` | 产生 `RecordingIntegrityChanges` 的 `changed` 条目，独立于 `RunResultChanges`。 |

`compareFields` 对双侧路径的并集排序，按路径字典序输出字段变化。`compareErrors` 固定先 Kind 后 Code。普通单值用 `compareValue`，报告路径由比较器预设。跨 Run 的 `ToolCall.ID` 和工具结果消息的 `ToolCallID` 不进入消息字段或匹配键。报告以 `Source.RunID` 定位 Run，以 `StepLocation` 的 CallID、Sequence 和时间定位 Step。 [字段比较](../../diff/compare.go) · [字段来源](../../diff/prepare.go)

### 消息历史与差异去重（`diff/messages.go`）

模型每次请求都携带消息历史，因此上一轮已报告的差异会自然出现在下一轮的请求体中。追加新消息时，只比较新后缀即可说明本轮变化。如果历史被裁剪或改写，同一个差异可能换到新的下标。`messageHistory` 在这种情况下从完整序列重新对齐，并结合已报告的替换关系及出现次数，保留真正新发生的修改。

```go
type pairKey struct {
    left, right string
}

type messageEdit struct {
    kind        Classification
    key         pairKey
    path        string
    left, right map[string]value
}

type messageHistory struct {
    budget      int
    left, right *request
    observed    map[pairKey]int
}

func messageEdits(left, right []message, leftStart, rightStart int, budget *int, previous map[pairKey]int) ([]messageEdit, error)
func (e messageEdit) changes(dst []FieldChange, prefix string) []FieldChange
func (h *messageHistory) initial(dst []FieldChange, left, right *request) ([]FieldChange, error)
func (h *messageHistory) compare(dst []FieldChange, left, right *request) ([]FieldChange, error)
```

1. `initial` 比较两侧首个 Model 请求的全部消息，将差异写入 `ConditionChanges`，并初始化已观察差异的次数和消息矩阵预算。只有一侧有 Model 请求时，初始消息没有可比对象。
2. `compare` 遇到双方都是各自首条请求的配对时跳过历史比较，初始消息已由 `initial` 处理。后续配对只有在两侧各自的上一条请求恰好为上一轮已比较的请求，且当前历史都保留各自前缀时，才从 `appendFrom` 开始比较新增后缀。追加路径可以报告与早先内容相同的新出现的差异。
3. 发生裁剪、重组、改写或对齐跨过某侧 Model Step 时，从两侧下标 `0` 回退到完整历史比较。`messageEdits` 先跳过相同前缀，再以规范化 `message.key` 寻找相同消息的 LCS。在两个匹配点之间，如果存在此前报告的替换关系，再做一次 LCS 以维持这些关系的配对。
4. 剩余未匹配区间按顺序把双侧消息配成替换，其余单侧消息记为增删。替换和删除使用基线下标，新增使用候选下标。路径使用整条请求里的下标，即使只比较新增后缀也是如此。
5. 完整历史比较以 `pairKey` 统计本轮差异的出现次数，每个关系只报告超过已记录次数的部分，最后用本轮统计替换历史统计。因此同一替换关系下标移动后可保持抑制，已经消失的关系再次新增时可见。 [消息对齐实现](../../diff/messages.go)

已有测试从双方相同的 `[prompt, context]` 开始。第二轮各自追加 `A` 与 `B`，同时候选换模型，产生 `model_input.model` 和 `model_input.messages[2].content`。第三轮双方都追加 `shared`，步骤保持 `unchanged`。第四轮基线删除 `context`，候选将 `shared` 改写，重新对齐后报告 `messages[1]` 删除和 `messages[2].content` 变化，而已报告的 `A/B` 关系被保留。第五轮共同追加 `end`，步骤再次保持 `unchanged`。 [消息裁剪与改写测试](../../diff/compare_test.go)

## 不完整录制、分歧与指标

`pending` 表示调用开始已被记录，所以仍可以比较它的输入及状态。比如一侧已经成功而另一侧仍 pending，报告可以在这个步骤标出状态差异，并据此定位首个分歧。缺少的 Finished 使输出、错误和完成时间仍然未知，比较器会跳过相应的结果字段。

单侧步骤的判断取决于后续证据。若两边在后面重新配对，中间的单侧步骤可标为增删。若已经到最后的配对点，对侧录制完整时仍可判定增删。对侧录制不完整时，尾部步骤只反映在 `not_observed`。Run 的最终状态、输出和执行错误也要等两边都观察到结束事实才能比较。 [不完整轨迹处理](../../diff/compare.go)

```go
func (r *DiffReport) compareConditions(left, right recording.Run, a, b preparedTrace, history *messageHistory) error
func (r *DiffReport) compareResult(left, right recording.Run, a, b *message)
func (r *DiffReport) recordLocations(t inspect.Trace, side string, protect func(string) string) []*StepLocation
func (r *DiffReport) addSingleSteps(left, right []*StepLocation, canRemove, canAdd bool)
func (r *DiffReport) compareStep(left, right inspect.Step, a, b preparedStep, here, there *StepLocation, history *messageHistory) error
```

| 观测情形 | `StepDiffs` | `RecordingIntegrityChanges` |
| --- | --- | --- |
| 两侧都有同一配对位置，候选缺 Finished | 比较 `status` 与可见输入。输出和错误留空，分类由已知变化决定。 | `unpaired_call` 指向候选的 Started。 |
| 基线有单侧 Step，后面还有配对点 | `removed`，即使候选录制在更后面中断。候选独有位置执行对称的 `added` 规则。 | 录制状态与其他观测缺口仍独立报告。 |
| 基线有单侧尾部 Step，候选录制完整 | `removed`。 | 无该位置的额外观测缺口。 |
| 基线有单侧尾部 Step，候选录制不完整 | 该位置进入完整性报告。 | `not_observed` 的 `side` 为 `candidate`，`step` 指向基线实际观察到的位置。反方向使用 `baseline`。 |
| 某侧的录制状态不是 `complete` | 已观察到的步骤继续按对齐规则处理。 | `tail_not_observed` 标记该侧。即使 Run 有 `FinishedAt`，录制失败仍会保留此标记。 |

`recordLocations` 先收集基线位置，再收集候选位置；位置来自原始 Step，标识文本经过保护。完整性条目先列录制状态和录制错误字段，再列各侧的 `tail_not_observed` 与 `unpaired_call`，最后列对齐时发现的 `not_observed`。如果没有任何配对点，则两侧所有单侧位置都使用尾部的对侧完整性规则。 [条目生成顺序](../../diff/compare.go)

`Run.Status` 与 `Run.RecordingStatus` 独立。已有结束事实的失败 Run 可以与成功 Run 产生 `run.status`、`run.output` 和 `run.error.*` 差异，而没有录制完整性差异。任一侧缺少 `FinishedAt` 时，整个 `RunResultChanges` 保持为空。两侧都有结束事实但录制失败时，已知的 Run 结果仍可比较。 [不完整录制与失败 Run 测试](../../diff/compare_test.go)

`FirstDivergence()` 优先返回 `StepDiffs` 中首个 `Modified`、`Added` 或 `Removed` 的零基下标。没有这样的 Step 且存在 `RunResultChanges` 时返回 `RunResult: true`，其余情况返回 `nil`。`ChangeCount()` 累加有变化的 Step 数，以及条件、运行结果和录制完整性的条目数。一个 Step 即使改动多项字段也只计一次，指标变化不计入。 [派生方法](../../diff/report.go)

```go
type RunMetrics struct {
    Duration *time.Duration
    Tokens   inspect.TokenUsageSummary
}

type StepObservations struct {
    Duration *time.Duration
    Usage    *agentscope.Usage
}

type StepMetrics struct {
    Baseline              *StepLocation
    Candidate             *StepLocation
    BaselineObservations  StepObservations
    CandidateObservations StepObservations
}

type Metrics struct {
    Baseline  RunMetrics
    Candidate RunMetrics
    Steps     []StepMetrics
}
```

Run 指标复用 `Trace.Summary()`，Token 保留 `complete`、`partial`、`unavailable` 三种覆盖状态和已知总数。单步 `Duration` 和 `Usage` 为 `nil` 时表示未知，JSON 耗时字段 `duration_ns` 使用纳秒。只有至少一项观测值不同的成对步骤才进入 `Metrics.Steps`。 [指标比较](../../diff/compare.go) · [覆盖统计](../../inspect/summary.go)

| 指标 | 来源与序列化 |
| --- | --- |
| `Metrics.Baseline`、`Metrics.Candidate` | 各自复用 `Trace.Summary()` 的耗时及 Token 摘要，即使相同也保留两份。Run 的 `FinishedAt` 缺失时，`duration_ns` 为 `null`。实际耗时是零时输出 `0`。 |
| `Tokens.ReportedCalls` | 成功且有 `ModelOutput.Usage` 的已观测 Model Step 数，Prompt、Completion、Total 分别汇总。 |
| `Tokens.MissingCalls` | 已观测的 Model Step 因 pending、失败或缺失 Usage 而无法统计的次数。未知尾部没有已观测 Step，也不会计入缺失次数。 |
| `Tokens.Status` | 零次上报为 `unavailable`，已上报且无缺失为 `complete`，其余为 `partial`。这里的 `complete` 只描述已观测 Model Step 的 Usage 覆盖。 |
| `Metrics.Steps` | 仅针对成对步骤。耗时或 Usage 欠缺时用 `null`，和已知零值有别。两侧都缺失时相等，双方有值时按值比较。每条保留 `baseline_observations` 和 `candidate_observations`，以及两侧定位。 |

变化的单步耗时、Usage 或覆盖率不会改变 `StepDiff.Classification`。例如模型响应完全相同但 Usage 从缺失变为已上报，该步仍可为 `unchanged`，同时进入 `Metrics.Steps`。 `ChangeCount()` 和 `FirstDivergence()` 都与该指标条目无关。 [指标测试](../../diff/compare_test.go)



## 包位置

```text
diff/report.go        — 比较的公开类型、JSON 契约、FirstDivergence 与 ChangeCount
diff/input.go         — 来源格式、步数限制与 Trace 校验入口
diff/prepare.go       — 消息、请求、Step 与 Trace 的字段预处理
diff/value.go         — 比较值、JSON 数值归一化与摘要
diff/align.go         — 通用加权 LCS 和资源限制
diff/messages.go      — 消息编辑计算、历史追加和回退
diff/compare.go       — 对齐路径、语义比较、录制完整性与指标的报告组装
diff/compare_test.go  — 合成 Trace 和算法边界测试
internal/jsonvalue/   — Diff、Replay 与 Evaluator 共用的 JSON 解析、比较和摘要
```

# 第十二层　查询、检查、导出、对比、评估与回归入口（`cmd/agentscope/`）

CLI 先按命令确定来源和读取权限。Inspect 可以展示诊断文件，比较、评估和回归需要原始业务数据。

```mermaid
flowchart TD
    A["解析命令、来源与选项"] --> B{"命令分组"}
    B -->|runs 和 export| C["连接 MySQL"]
    C -->|runs| D["分页输出摘要与游标"]
    C -->|export| E["按 Run ID 导出原始或诊断文件"]
    B -->|分析命令| F["校验来源与所需配置"]
    F -->|inspect| G["从 Run 或快照生成受保护的报告"]
    F -->|diff、eval、test| H["读取 Run 或原始 Replay 文件"]
    H -->|diff| I["比较两条轨迹"]
    H -->|eval| J["评估单条轨迹"]
    H -->|test| K["逐案回归"]
    I --> M["输出文本或 JSON 报告"]
    J --> M
    K --> M
    G --> M
    B --> X["sdk-run 或 sdk-snapshot"] --> Y["投影后检查、同版比较或预算评估"]
    B --> Z["test --trace-suite 按案例选择来源"]
```

## 以来源选择读取入口

| 命令 | v1 的 run、snapshot | v2 的 sdk-run、sdk-snapshot |
| --- | --- | --- |
| inspect | Build 和展示保护，允许诊断文件 | Describe 输出时间线 |
| diff | Compare 比较两份原始历史 | Align 比较两份 SDK 历史 |
| eval | 解析完整规则集 | 解析非负预算上限 |
| test | 原 Suite 或 Trace Suite | Trace Suite |

[SDK 来源解析](../../cmd/agentscope/sdk_source.go)按指定种类读数据库或文件。[Diff](../../cmd/agentscope/sdk_diff.go) 要求两侧版本一致。跨版本预算按案例独立判定。`runs` 和 `export` 仍只支持 v1。下列示例使用仓库样本，最后一条包含证据不完整的案例。

```sh
go run ./cmd/agentscope inspect sdk-snapshot testdata/snapshots/v2-sync.json --json
go run ./cmd/agentscope diff sdk-snapshot testdata/snapshots/v2-sync.json sdk-snapshot testdata/snapshots/v2-sync.json --json
go run ./cmd/agentscope eval sdk-snapshot testdata/snapshots/v2-sync.json --rules testdata/evaluate/sdk-budget.json
go run ./cmd/agentscope test --trace-suite testdata/regression/trace-suite.json --json
```

下文的 Loader、Diagnostic Export 和完整规则集属于 v1 路径。SDK 来源由独立的解析入口处理。

`cmd/agentscope` 处理已有数据。排查一次差异时，先用 `runs` 按时间和运行状态定位两条录制，再用 `diff` 得到分歧所在的 Step。报告中的 Run ID 与 Sequence 可以回到 `inspect` 查找已有明细。需要跨环境比较时，`export` 可以把一个数据库 Run 导出为 Replay Snapshot。启动新 Run 或执行重放仍走第七层的 `examples/demo`。

## 命令与来源

| 命令 | 当前行为与来源 |
| --- | --- |
| `agentscope runs` | 从 MySQL 查询 Run 摘要；支持 `--agent-type`、`--status`、`--recording-status`、`--from`、`--to`、`--limit`、`--cursor` 与 `--json`。 |
| `agentscope inspect run <run-id>` | 从 MySQL 读取一致性 Snapshot，构造受保护的 Trace；支持 `--policy`、`--truncate-policy`、`--max-text-bytes` 和 `--json`。 |
| `agentscope inspect snapshot <path>` | 打开本地 Replay Snapshot 或 Diagnostic Export，经 Loader 校验后离线检查；支持同一组展示选项，不需要 MySQL DSN。 |
| `agentscope export run <run-id> --format replay` | 从 MySQL 读取 Snapshot，导出原始 Replay 文件；可选 `--out`、`--json`，不接受诊断处理选项。 |
| `agentscope export run <run-id> --format diagnostic` | 从 MySQL 导出经保护的 Diagnostic 文件；可选 `--out`、`--policy`、`--truncate-policy`、`--max-text-bytes` 和 `--json`。 |
| `agentscope diff (run ID \| snapshot PATH) (run ID \| snapshot PATH)` | 第一组来源为基线，第二组为候选。两边独立选择 MySQL Run 或本地 Replay Snapshot，支持 `--json` 与 `--show-unchanged`。 |
| `agentscope eval (run ID \| snapshot PATH) --rules PATH` | 读取并编译版本化规则，检查单条原始 Trace。默认输出文本，可选 `--json`。 |
| `agentscope test --suite PATH [--json]` | 批量评估已有 Run 或原始快照。每案可指定独立基线生成 Diff，按 Case 顺序汇总。 |

`runs` 默认每页取二十条，`--from` 和 `--to` 使用 RFC3339 时间，语义为左闭右开。JSON 响应在有下一页时返回 `next_cursor`。CLI 将最后一条已返回记录的 `RunCursor` 编成不带填充的 Base64 URL 字符串。下一次请求需要另行传入相同的原始筛选条件。输出列表先保护摘要字段，若游标 ID 被判定含凭证，命令也会拒绝输出游标。

Inspect 与诊断导出在读取 Snapshot 前解析展示策略。`--policy` 指定脱敏，`--truncate-policy` 指定额外截断，两类文件使用 `{"rules":[{"target":"...","path":"..."}]}` 的结构。`--max-text-bytes 0` 关闭可配置截断，强制凭证保护仍会执行。位置参数之后也可放置选项。文本与 JSON 由同一份受保护的数据生成。

## 数据库配置与输出错误

```go
const dsnKey = "AGENTSCOPE_MYSQL_DSN"

type usageError struct { error }

func run(ctx context.Context, args []string, out, stderr io.Writer) int
func connect(ctx context.Context) (*mysqlstorage.Recorder, func(), error)
```

有数据库来源的命令先查 `AGENTSCOPE_MYSQL_DSN`，环境变量未设置时读取项目根目录的 `.env`。空 DSN、格式无效和缺少库名都按配置错误处理。有效配置交给 `sql.OpenDB`，命令结束后关闭连接。仅使用文件来源的 Inspect、Diff 和 Eval 无需数据库配置或模型凭证。

| 退出码 | 实际语义 |
| --- | --- |
| `0` | 命令成功。查询无结果时文本输出 `No runs found`。Diff 比较成功时返回 `0`，包括发现差异的情况。 |
| `1` | Eval 已写出完整报告且至少一条规则未通过，包含证据不足。Test 已写出完整报告且至少一案失败，执行错误数为零。 |
| `2` | 参数、选项或配置错误，包括非法筛选、时间、游标及策略配置。 |
| `3` | 文件读取、数据库访问、导出 I/O 或其他执行错误。Diff 拒绝诊断文件、遇到结构错误或触发资源上限时也返回 `3`。 |

顶层 `run` 在写入 stderr 前使用 `snapshotfile.DisplayText`，查找内置凭证模式和从环境变量或 `.env` 收集的值，并限制错误文本长度。Inspect 的详细输出采用 `inspect.Report`，导出的回执只需要格式与受保护的路径。 [CLI 分发](../../cmd/agentscope/main.go) · [CLI 配置](../../cmd/agentscope/options.go)

## export 的文件提交边界（`cmd/agentscope/export.go`）

```go
func atomicWrite(path string, write func(io.Writer) error) error
```

文件 Writer 接收任意 `io.Writer`，能在写入前准备好完整数据，但设备写入失败时仍可能留下部分字节。CLI 在目标目录创建临时文件，等 Writer、`Sync` 和 `Close` 都成功后，才用 `os.Rename` 提交正式路径。中途失败会清理临时文件。这样可以在写入原始数据或处理后数据时使用相同的文件提交过程。 [文件 Writer](../../snapshotfile/v1_file.go) · [CLI 文件提交](../../cmd/agentscope/export.go)

默认目录是被 Git 忽略的 `.agentscope/snapshots/`，默认名为 `run-<id>.<format>.json`。包含不安全字符、过长或被识别含凭证的 ID 会转成 SHA-256 十六进制串。传入 `--out` 时，目标父目录必须已经存在。第九层定义 Replay 文件值的保留规则和诊断文件的展示保护。

## diff 的来源装配与输出（`cmd/agentscope/diff.go`）

```go
type snapshotReader interface {
    Snapshot(context.Context, string) (recording.Snapshot, error)
}

type diffSource struct{ kind, reference string }

func parseDiffSource(kind, reference string) (diffSource, error)
func (s diffSource) load(ctx context.Context, store snapshotReader) (diff.Input, error)
func loadSnapshotFile(ctx context.Context, path string) (snapshotfile.LoadedSnapshot, error)
func runDiff(ctx context.Context, args []string, out io.Writer) error
func printDiff(out io.Writer, r diff.DiffReport, showUnchanged bool) error
```

Diff 先解析基线和候选四个位置参数，再为两侧选择读取路径。MySQL 来源返回原始 Snapshot，文件来源由共享的 `loadSnapshotFile` 保留 Loader 确认的格式。二者经过 `inspect.Build` 后形成 `diff.Input`。此后由比较器验证来源与执行语义，CLI 接收完整结果再选择文本或 JSON。 [CLI 比较](../../cmd/agentscope/diff.go) · [共享文件加载](../../cmd/agentscope/inspect.go)

| 函数或入口 | 处理过程 |
| --- | --- |
| `run` | 顶层帮助列出 `diff` 的双来源语法。向 `runDiff` 传递子命令参数。`usageError` 映射为 `2`，其余错误映射为 `3`。写入 stderr 前统一执行凭证保护。 |
| `parseFlags` / `parseDiffSource` | 除选项外要求四个位置参数。Run ID 非空、无首尾空白且最多 255 字节。文件路径只要求去掉首尾空白后仍非空，传给 `os.Open` 的是原路径。来源名称固定为 `run` 与 `snapshot`。 |
| `diffSource.load` | `run` 调用 `Snapshot(ctx, id)`，`snapshot` 打开文件交给 `Loader.Load`。二者都调用 `inspect.Build`，再把 `LoadedSnapshot.Format` 传到 `diff.Input`。CLI 为加载错误补上 `baseline:` 或 `candidate:`。 |
| `loadSnapshotFile` | 打开文件，调用默认 `snapshotfile.Loader{}.Load(ctx, file)` 并关闭文件。Inspect、Diff 和 Eval 共用加载入口，Inspect 支持对 Diagnostic Export 生成受保护展示。 |
| `runDiff` | 两组来源都合法后才装配连接，任一侧为 Run 时只装配一次 Reader。先加载基线，再加载候选，随后比较。成功报告生成后才开始 stdout 写入。 |
| `credentials` | 收集环境变量和项目根目录 `.env` 中的已知凭证值，包含 MySQL DSN 值及能解析出的密码。值随 `diff.Options.Credentials` 传入比较器，也用于 stderr 的保护。 |
| `printDiff` | 依次输出来源和总数、条件、变化 Step、Run 结果、完整性与指标。各细节按 JSON 序列化后输出在对应文本标签下。缺少首个分歧时，末尾输出 `First Divergence: none`。 |

`--json` 和 `--show-unchanged` 可放在位置参数前后，`--` 后面的部分按位置参数解释。Diff 只支持这两个选项，Inspect 和诊断导出使用的保护选项在此会被拒绝。数据库配置错误与实际读取错误分别使用 `2` 和 `3`。Loader 可以打开结构有效的 Diagnostic Export，随后 `Compare` 根据格式拒绝把它用于业务值比较。 [选项解析](../../cmd/agentscope/options.go) · [错误分发](../../cmd/agentscope/main.go) · [Diff CLI](../../cmd/agentscope/diff.go)

两侧共用同一 Reader 时仍各自调用 `Snapshot`，每次只读事务仅保证本侧 Run 和事件一致。若有活动写入，两侧对应不同的读取时点。文件则先受单份 16 MiB 文件上限、Envelope、版本、摘要及 DTO 校验约束，再进入比较资源检查。Context 用于两条来源的读取过程，`Compare` 通过自身的步数和矩阵预算限制内存计算。 [MySQL Snapshot](../../internal/storage/mysql/snapshot.go) · [文件 Loader](../../snapshotfile/v1_file.go) · [比较入口](../../diff/compare.go)

命令成功执行时以 `0` 退出，即使报告里已有变化。脚本可以用 `change_count` 看变化总量，用 `first_divergence` 定位执行分歧，或者单独检查条件与录制完整性。`--json` 保留完整可判断对齐。默认文本只展开变化 Step，`--show-unchanged` 可显示其余配对，文本编号从一开始。如果首个分歧来自 Run 结果，文本会在结果段标注。后续变化的标签只描述先后顺序。

来源、结构或预算错误会在开始写报告前返回，因此 stdout 中没有比较结果。已经开始输出后发生的 I/O 错误由写入方返回，调用方需要按退出码判断是否完整收到报告。 [文本与 JSON 输出](../../cmd/agentscope/diff.go) · [报告派生方法](../../diff/report.go) · [错误输出测试](../../cmd/agentscope/diff_test.go)

```bash
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json snapshot testdata/diff/diff-candidate.json --show-unchanged
go run ./cmd/agentscope diff run baseline-run-id run candidate-run-id --json
go run ./cmd/agentscope diff run baseline-run-id snapshot testdata/diff/diff-candidate.json
go run ./cmd/agentscope diff snapshot testdata/diff/diff-baseline.json run candidate-run-id
```

## eval 的来源装配与退出码（`cmd/agentscope/eval.go`）

```go
func runEval(ctx context.Context, args []string, out io.Writer) (bool, error)
func readRules(path string) (evaluate.RuleSet, error)
func readConfig(path string) ([]byte, error)
```

`runEval` 先检查 `run ID` 或 `snapshot PATH`、`--rules` 与 `--json`，然后读取并编译规则。`readRules` 最多读取 `snapshotfile.MaxFileBytes + 1`，用额外的一个字节探测超过 16 MiB 的配置。文件打开或读取错误返回退出码 `3`，超限或配置内容非法包装为 `usageError`，返回 `2`。因此配置错误会在连接数据库或读取快照之前返回。 [命令实现](../../cmd/agentscope/eval.go) · [错误用例](../../cmd/agentscope/eval_test.go)

`run` 来源读取 MySQL 一致性快照。`snapshot` 来源复用现有 Loader 校验文件，并要求格式为 Replay Snapshot。Diagnostic Export 返回 `3`。两条路径都用 `inspect.Build` 生成原始 Trace，把收集到的凭证值传给 `evaluate.Evaluate`。文本和 JSON 共用评估结果，保留通过项与失败项。JSON 的 `step_index` 从 0 开始，终端 Step 编号从 1 开始，事件 Sequence 原样保留。 [文件入口](../../cmd/agentscope/inspect.go) · [评估入口](../../evaluate/evaluate.go)

M2.4 将有界读取提取为 `readConfig`，由 `readRules` 和 `runTest` 共用。两条命令也共用 `writeReport`。缓冲 Writer 在底层把无错误的短写转换为 `io.ErrShortWrite`，包括大报告绕过缓冲直接写入的情形。写入或 Flush 失败返回 `3`。Eval 完整输出后才按 `Passed()` 返回 `0` 或 `1`。CI 应调用编译后的可执行文件获取原始退出码。 [退出码分发](../../cmd/agentscope/main.go) · [共用报告写入](../../cmd/agentscope/test.go) · [输出故障测试](../../cmd/agentscope/eval_test.go)

```bash
agentscope eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-pass.json
agentscope eval snapshot testdata/diff/diff-baseline.json --rules testdata/evaluate/eval-rules-fail.json --json
agentscope eval run RUN_ID --rules testdata/evaluate/eval-rules-fail.json --json
```

## 包位置

```text
cmd/agentscope/main.go    — 子命令分发、帮助信息与退出码
cmd/agentscope/runs.go    — 列表筛选、游标编码与文本/JSON 输出
cmd/agentscope/inspect.go — MySQL/文件检查、受保护报告与文本/JSON 输出
cmd/agentscope/export.go  — 格式选择、Writer 调用与临时文件提交
cmd/agentscope/diff.go    — 双侧来源装配与 Diff 报告输出
cmd/agentscope/eval.go    — 单条来源、规则文件、报告输出和写入检查
cmd/agentscope/test.go    — Suite 配置、混合来源、输出与 Case 退出码汇总
cmd/agentscope/options.go — MySQL 连接、凭证收集、参数和诊断策略
```

# 第十三层　确定性评估（`evaluate/`）

评估器先校验规则与轨迹，再逐条判断证据。输入损坏会终止评估，业务违规和证据缺口则保留在报告内。

```mermaid
flowchart TD
    A["规则 JSON"] --> B["ParseConfig 与 Compile"]
    B --> C["RuleSet"]
    D["原始 inspect.Trace"] --> E["校验 Trace 并准备 facts"]
    C --> E
    B -->|规则非法| F["返回 Go error"]
    E -->|轨迹非法| F
    E -->|有效| G["按声明顺序执行所有规则"]
    G --> H["记录 Observation 并定位各项问题"]
    H -->|确认违规| I["AssertionFailed"]
    H -->|必要事实缺失| J["InsufficientEvidence"]
    H -->|无问题| K["通过"]
    I --> L["逐条生成 RuleResult"]
    J --> L
    K --> L
    L --> M["EvalResult 汇总通过数与问题数"]
    X["trace.Trace 和 Budget"] --> Y["统计 Started 和 Confirmed"] --> Z["Verdict"]
```

## Trace 预算如何处理证据缺口

[CheckBudget](../../analysis/evaluate/budget.go) 接受统一轨迹和 Budget。三个可选字段都是指针，省略表示不检查，零表示上限为零。空预算或负数返回 error。CLI 在加载历史前拒绝无效配置。

| JSON 字段 | 计数依据 | Verdict 中的定位 |
| --- | --- | --- |
| max_models | 已开始的模型调用，流式帧不另计 | ModelStarts |
| max_tools | 已开始的工具调用，模型只声明但未执行的工具不计 | ToolStarts |
| max_tokens | 最终响应已确认的 Token 合计 | Usage.Calls |

任一已知值严格超过上限即可判 failed。若没有超限，轨迹未闭合，或启用 Token 限制但 Usage 不完整或无效，则返回 insufficient_evidence。MissingRunEnd 和 MissingCallEnds 分别标出缺失的运行终点和未闭合调用的开始序号。证据充分且均在上限内才返回 passed。

例如上限为 100，第一轮确认 90，第二轮只在流中观察到 20 就中断。此时 Confirmed 为 90，不能把观察值相加后宣告超限。若第一轮已确认 101，同样的中断仍足以判失败。只限制调用次数时，完整轨迹缺少 Usage 不影响次数判定。

以下为 [v1 Evaluate](../../analysis/evaluate/v1.go) 的完整规则语义。

v1 评估只读一条原始 `inspect.Trace`。例如，要验证某个输入是否会触发超时，可以同时断言 `failed`、`timeout` 和 `context.deadline_exceeded`。三条都符合时，Run 执行失败而评估通过。评估器不访问数据库、不运行 Agent，也不消费 Replay 游标。

## 规则编译

```go
type RuleType string

type Rule struct {
    ID       string          `json:"id"`
    Type     RuleType        `json:"type"`
    Tool     string          `json:"tool,omitempty"`
    Path     *string         `json:"path,omitempty"`
    Expected json.RawMessage `json:"expected,omitempty"`
    Min      *int64          `json:"min,omitempty"`
    Max      *int64          `json:"max,omitempty"`
}

type RuleSet struct { rules []compiledRule }

func Compile(rules []Rule) (RuleSet, error)
func ParseConfig(data []byte) (RuleSet, error)
func Evaluate(trace inspect.Trace, rules RuleSet, credentials ...string) (EvalResult, error)
```

`Compile` 检查所有规则后才返回可用的 `RuleSet`。`compiledRule` 保存已复制的上下限、解析后的路径片段、规范化的期望值或编译好的正则。按值保存这些数据后，调用方修改原始 `Rule` 不影响后续评估。规则 ID 必须唯一。ID、工具名及错误码都不能留空或带首尾空白。

`ParseConfig` 接受且仅接受 `schema_version` 与 `rules` 两个顶层字段。`SchemaVersion` 为 `"1.0.0"`，与快照版本各自演进。规则数组必须非空。配置解析先校验 UTF-8、字段名、重复键和字段类型，再交给 `Compile` 校验各规则所需的字段组合。JSON 中的 `min` / `max` 要使用可读为 `int64` 的整数字面量。`Min`、`Max` 和 `Path` 用指针保留零上限与空路径。Go 中字符串期望写为 ``json.RawMessage(`"Stock"`)``，JSON 空值写为 `json.RawMessage("null")`，nil 表示未提供期望。

`tool` 只用于工具规则。`path` 为两种 JSON 断言必填，空字符串也是合法路径。`expected` 只用于 Run 结果和工具参数断言，其中状态限定为 `succeeded` 或 `failed`，错误类别限定为核心领域的 `ErrorKind` 常量，正则在编译阶段校验。两个预算需要非负 `max`，工具次数要求至少一个非负边界，同时存在时 `min ≤ max`。 [规则编译](../../evaluate/compile.go) · [配置解析](../../evaluate/config.go)

| RuleType 常量 | JSON 类型 | 读取的事实 |
| --- | --- | --- |
| `RunStatus` | `run.status` | 已结束 Run 的 `succeeded` 或 `failed`。 |
| `RunErrorKind`、`RunErrorCode` | `run.error_kind`、`run.error_code` | 只读取 `Run.Error`，录制错误和已恢复的调用错误不能满足断言。 |
| `OutputContains`、`OutputRegex` | `output.contains`、`output.regex` | 对最终 Content 做区分大小写的包含检查或 Go 正则匹配，空字符串仍可检查。 |
| `OutputJSON` | `output.json` | 整段 Content 必须是单个 JSON 值。非法 JSON、路径缺失和值不符均产生断言失败。 |
| `ToolRequired`、`ToolForbidden` | `tool.required`、`tool.forbidden` | 从 Tool Step 判断是否实际开始调用。禁止调用时逐次定位全部违规。 |
| `ToolCount` | `tool.count` | 同名调用数对照含边界的 `min`、`max`。至少指定一项，超限时定位首次超过上限的调用。 |
| `ToolArguments` | `tool.arguments` | 检查每个同名 Step 的 `ToolInput`，包括失败或未完成调用。完整录制中零次调用也会失败。 |
| `BudgetModelCalls` | `budget.model_calls` | 比较模型 Started 数和 `max`，包括失败和未完成调用。 |
| `BudgetTotalTokens` | `budget.total_tokens` | 将已报告的总用量与 `max` 比较。用量为负或累加溢出时拒绝输入。 |

`output.json` 与 `tool.arguments` 使用 JSON Pointer。空路径取根，`/a~1b/~0/0` 依次取字段 `a/b`、字段 `~` 和数组首项。对象键序无关，数组顺序敏感。数字按数学值相等，`1e0` 与 `1.0` 相等，字符串 `"1"` 与数字 `1` 不等。显式 `null` 可以匹配，缺失字段不能匹配。 [规则](../../evaluate/rule.go) · [配置](../../evaluate/config.go) · [路径](../../evaluate/json.go)

除了空路径，合法路径以 `/` 开头，转义只接受 `~0` 和 `~1`。数组查询仅接受规范的非负十进制下标，越界、前导零、`-` 或经过标量后继续查找都返回字段缺失。路径合法性在编译时检查，查询失败定位到相应的 `run.output.content` 或 `tool_input` 路径。 [Pointer 解析与断言](../../evaluate/json.go)

## 执行与结果

`Evaluate` 拒绝零值规则集与损坏的 Trace，调用方可用 `errors.Is` 区分 `ErrInvalidRules` 和 `ErrInvalidTrace`。每次评估先执行 `Trace.Validate`，再准备 `facts`，保存本次 Trace、模型和工具的全局下标、用量缺口、摘要及解析后的 JSON。工具入参会逐一解析，即使规则集没有入参断言，重复键也会使整个输入返回 `ErrInvalidTrace`。只有存在 `output.json` 规则且 Run 已保存 Output 时才解析 Content。Content 非法或有重复键时，只影响对应的 JSON 断言，其他规则继续执行。 [输入准备](../../evaluate/input.go) · [JSON 失败语义](../../evaluate/run.go)

规则按声明顺序生成结果，任何一条未通过后仍会执行其余规则。禁止调用与工具入参规则按原始 Step 顺序记录违规。同名工具的索引只用于查找，定位始终使用全局位置。调用方提供的 `credentials` 只保护报告中的 Run ID、规则 ID、工具名、CallID 与路径。评估使用原始业务值，报告使用安全摘要。 [执行入口](../../evaluate/evaluate.go)

| 类型 | 字段与方法 |
| --- | --- |
| `EvalResult` | `RunID`、`RecordingStatus` 和 `Results []RuleResult`。`Passed()` 要求有规则且全部通过。`PassedCount()` 统计通过的规则数，`IssueCount()` 统计所有问题。 |
| `RuleResult` | `ID`、`Type`、`Tool`、`Observation *Observation` 和 `Issues []Issue`。`Passed()` 等价于没有 Issue。 |
| `Observation` | `Min *int64`、`Max *int64`、`Observed int64` 保存上下限和观测数量。Token 预算另有 `Tokens *inspect.TokenUsageSummary`、`MissingUsage []Location`。 |
| `Issue` | `Reason`、`Location`、`Expected`、`Actual` 和 `Message`。业务内容只提供类型、长度或数量摘要。 |
| `Reason` | `AssertionFailed` 表示确认违规，`InsufficientEvidence` 表示缺少必要事实。两者都会产生完整结果，Go error 为 nil。 |
| `Location` | `Path` 标明字段。`StepIndex *int` 从 0 开始，终端加一。`StartedSequence` 和 `CallID` 指向原始调用。缺失尾部用 `Gap` 说明，保留 nil 下标。 |

`EvalResult.MarshalJSON` 从明细计算 `passed`、`rule_count`、`passed_count`、`failed_count` 和 `issue_count`。`RuleResult.MarshalJSON` 计算单条规则的 `passed`。一条禁止调用规则可以产生多条 Issue，因此失败规则数和问题数可能不同。 [结果类型](../../evaluate/result.go) · [执行入口](../../evaluate/evaluate.go)

## 录制中断时的规则结论

Run 是否结束、录制是否完整、模型 Usage 是否上报是三个独立事实。结束后的录制即使有缺口，已经保存的状态、输出与执行错误仍能用于断言。工具与预算规则依赖调用记录，不能用已知的 Run 状态推断调用历史完整。下表中“失败”表示 `assertion_failed`，“证据不足”表示 `insufficient_evidence`，两种结果都保留 Issue。

| 规则 | 可以确认的情况 | 证据不足的情况 |
| --- | --- | --- |
| Run 状态、执行错误、输出 | 已保存的最终字段直接比较。已结束且有执行错误时，缺少 Output 可以判输出断言失败。已结束但无执行错误，且完整录制、状态成功或已有 Output，可判要求错误的断言失败。 | Run 未结束。失败且录制不完整，又没有 Output 或执行错误时，错误断言缺少证据。录制不完整且没有 Output 和执行错误时，输出断言也缺少证据。 |
| 必需工具、调用次数下限 | 已观测次数达到下限即通过。完整录制中低于下限则失败。 | 已观测次数不足且录制不完整。 |
| 禁止工具、调用次数上限 | 禁止的工具每次实际 Started 都构成违规。超限时定位第一个越界调用。完整录制中未超限可以通过。 | 违规尚未出现，录制仍有尾部缺口。 |
| 工具入参 | 每个同名 Step 都可检查，包括未完成的 Step。已见违规逐条报告。完整录制有调用且全部匹配时通过，零次调用时失败。 | 录制不完整且所有已见调用都符合断言，包括尚未见到该工具的情形。 |
| 模型调用上限 | 所有 Model Started 均计数，定位首次超限的 Model Step。完整录制零次调用满足 `max: 0`。 | 已观测次数未超限，录制还可能缺少模型调用。 |
| Total Tokens 上限 | 已知 Total Tokens 大于上限即确认超限，Issue 指向 `total_tokens`。未超限且两种覆盖均完整才通过。 | 已知用量未超限，但有未报告 Usage、录制尾部缺口或零模型调用。零模型调用的 Usage 覆盖仍为 `unavailable`。 |

工具次数的上下限独立检查。例如已见两次调用、录制中断且要求恰好两次时，下限成立，上限仍有一个缺口。Token 预算遇到超限时，`Observation` 仍保留覆盖状态和缺失 Usage 的位置。若尚未超限，每个缺失 Usage 的 Model Step 可以产生一个 Issue，录制尾部缺失还会产生一条独立的 Issue。 [Run 规则](../../evaluate/run.go) · [工具约束](../../evaluate/tool.go) · [预算规则](../../evaluate/budget.go)

## 从原始快照调用 Go API

下面的包装函数接收一个快照 Reader 和规则文件字节。Loader 负责识别文件格式和校验结构，包装函数检查来源，`Evaluate` 只接收原始 Trace。直接使用内存 Trace 时，调用方需要从来源保留这一约定。数据库来源可把 `store.Snapshot(ctx, id)` 的返回值直接交给 `inspect.Build`。 [Loader](../../snapshotfile/v1_file.go) · [评估入口](../../evaluate/evaluate.go)

```go
package example

import (
    "context"
    "errors"
    "io"

    "github.com/resonaaaaa/AgentScope/evaluate"
    "github.com/resonaaaaa/AgentScope/inspect"
    "github.com/resonaaaaa/AgentScope/snapshotfile"
)

func EvaluateReplayFile(ctx context.Context, src io.Reader, config []byte) (evaluate.EvalResult, error) {
    rules, err := evaluate.ParseConfig(config)
    if err != nil {
        return evaluate.EvalResult{}, err
    }
    loaded, err := (snapshotfile.Loader{}).Load(ctx, src)
    if err != nil {
        return evaluate.EvalResult{}, err
    }
    if loaded.Format != snapshotfile.ReplaySnapshot {
        return evaluate.EvalResult{}, errors.New("use a Replay Snapshot for evaluation")
    }
    trace, err := inspect.Build(loaded.Snapshot)
    if err != nil {
        return evaluate.EvalResult{}, err
    }
    return evaluate.Evaluate(trace, rules)
}
```

编译规则集后可直接对多条 Trace 调用 `Evaluate`，省去重复编译。`err == nil` 表示评估完成，调用方再用 `result.Passed()` 决定业务结论。规则未通过时通过 `result.Results` 读取全部规则结果及定位。

## 包位置

```text
evaluate/rule.go、compile.go    — 规则定义与编译
evaluate/config.go             — 版本和严格配置解析
evaluate/evaluate.go、result.go — 执行顺序、Issue、观测信息和 JSON 汇总
evaluate/input.go、json.go      — Trace 校验、覆盖信息、JSON Pointer 和相等断言
evaluate/run.go                 — 状态、执行错误和输出断言
evaluate/tool.go                — 已开始的工具调用、次数和逐次入参检查
evaluate/budget.go              — 模型调用与 Total Tokens 上限
```

# 第十四层　回归测试集与 Go Testing Helper

Suite 对已有记录做回归。Go 测试还可以运行当前 Agent，通过 ReplayCase 或 RecordCase 取得独立的用例结果。

```mermaid
flowchart TD
    A["test 命令或 Go 调用方"] --> B["ParseSuite 与 Suite.Run"]
    B --> C["逐案读取候选记录"]
    C --> D["EvaluateCase 评估候选，按需比较基线"]
    D --> E["按声明顺序汇总 SuiteResult"]
    E --> F["输出回归报告"]
    G["Go 测试中的 ExecuteAgent"] -->|ReplayCase| H["按历史快照严格重放"]
    H -->|重放通过| I["按需评估历史证据"]
    G -->|RecordCase| J["内存录制新候选并评估"]
    J --> K["返回 CaseResult 和候选快照"]
    I --> L["CaseResult"]
    K --> M["RequirePass 检查结果与错误"]
    L --> M
    X["TraceCase 列表"] --> Y["CheckTraces"] --> Z["ExitCode 或 RequireTracePass"]
```

## 跨来源的预算回归

[Trace Suite 样例](../../testdata/regression/trace-suite.json) 使用 `schema_version` 值 `trace-budget/1`。每个 cases 项提供 kind、reference 和 budget。[CLI](../../cmd/agentscope/trace_budget.go) 以套件所在目录解析相对文件路径，以 Run ID 读取数据库。四种来源可以混排，诊断导出不能作为预算证据。

[TraceCase](../../regression/trace_budget.go) 将来源封装为 `Load(context.Context) (trace.Trace, error)` 并携带 Budget。`CheckTraces` 按声明顺序填充 TraceResults，加载函数缺失、读取失败或上下文取消时相应位置为 error。这样即使前一项读取失败，后续结果的下标仍与原清单对应。

全部通过退出 0，失败或证据不足退出 1，空套件或 CLI 配置无效退出 2，运行错误退出 3。运行错误优先于预算失败。Go 测试可把结果交给 [RequireTracePass](../../agentscopetest/trace.go)，空结果或首个未通过项会终止测试。失败信息用从 1 开始的案例编号和状态定位，避免输出原始载荷与加载错误正文。

## v1 Suite 与录制重放测试

M2.4 在两个入口复用同一套评估逻辑。CLI `test` 批量读取已有历史。Go Helper 在调用方的测试内注入模型、工具和 Agent 执行函数，支持严格重放与新录制，再把相应证据交给 `regression.EvaluateCase`。

## 历史轨迹回归（`regression/`）

```go
func ParseSuite(data []byte) (Suite, error)
func (s Suite) NeedsMySQL() bool
func (s Suite) Run(ctx context.Context, resolve ResolveSnapshot, credentials ...string) (SuiteResult, error)

type ResolveSnapshot func(context.Context, Source) (Resolution, error)
type LoadBaseline func(context.Context) (Resolution, error)
func EvaluateCase(ctx context.Context, id string, candidate Resolution, rules *evaluate.RuleSet,
    baseline LoadBaseline, credentials ...string) CaseResult
```

| 类型 | 字段与行为 |
| --- | --- |
| `Suite` | 保存有序的已编译 Case，每个 Case 绑定一份可复用的 `evaluate.RuleSet`。 |
| `Source` | `Kind` 取 `run` 或 `snapshot`，分别使用 `RunID` 或 `Path`。路径由调用方解析。 |
| `Resolution` | `Snapshot` 为同一次原始读取，`Format` 为可选文件格式。文件来源要求 Replay Snapshot。 |
| `CaseResult` | `ID`、`Status`、`Evidence`，以及可选的 `Evaluation`、`Diff`、`Replay`、`Error`。`Passed()` 判断状态是否为 `passed`。 |
| `Comparison` | 嵌入 `diff.DiffReport`，并持有 `ChangeCount` 与 `FirstDivergence`。 |
| `ReplayReport` | 保存 `Passed`、偏离 `Kind`、`RunID`、`Sequence`、`Field` 及安全的 `Expected`、`Actual`。 |
| `CaseError` | 以 `Stage`、`Kind` 和固定的 `Message` 表示阶段故障。 |
| `SuiteResult` | `Cases` 有序，`Counts()` 生成为 `total/passed/failed/errors`，`Passed()` 要求至少有一案且全部通过。 |

`ParseSuite` 校验外层 JSON 和来源，再调用 `evaluate.ParseConfig`。CLI 在配置通过后才装配 MySQL Reader，纯文件 Suite 只读取本地数据。`EvaluateCase` 先评估候选，再按需读取基线。已完成评估后发生的比较故障会与评估明细一同返回。取消上下文后，尚未执行的 Case 按原顺序记录取消。 [Suite 配置](../../regression/config.go) · [评估入口](../../regression/trace.go) · [结果](../../regression/result.go)

Suite 版本独立为 `1.0.0`。顶层只接受 `schema_version`、`rule_sets` 和 `cases`。规则集用 `id` 和 `config` 声明，后者以原始 JSON 字节交给 Evaluator，每组只编译一次。Case 用 `rule_set` 引用已声明的规则组，`candidate` 必填，`baseline` 可省略，显式 `null` 无效。来源只接受 `kind` 及其对应的 `run_id` 或 `path`。解析拒绝未知字段、重复对象键、重复 ID 和无效引用，输出错误可用 `errors.Is(err, regression.ErrInvalidSuite)` 识别。 [配置实现](../../regression/config.go) · [严格字段解析](../../regression/json.go) · [实际 Suite 样本](../../testdata/regression/suite.json)

`Suite.Run` 要求已编译的非空 Suite、Context 和 Resolver。Case 按声明顺序执行，单案出错后仍保留其余结果。文件来源必须明确携带 `ReplaySnapshot` 格式。直接使用 `EvaluateCase` 时，空格式可表示内存或数据库快照，`rules == nil` 允许 Go Helper 只验证重放、录制或生成比较结果。CLI Suite 的每案均有规则组。

| 状态 | 如何得出 |
| --- | --- |
| `passed` | 已请求的步骤全部完成，规则通过或 Go 调用方未请求规则。 |
| `failed` | 规则有 `assertion_failed` 或 `insufficient_evidence`。Go 严格重放偏离也可得到此状态。 |
| `error` | 候选、评估、基线或比较阶段无法完成。Case 保留已经生成的评估结果。 |

有基线时，规则未通过也会继续加载基线和比较。`Comparison` 保留完整 Diff 以及变化数和首个分歧。差异本身不改变 Case 状态。`CaseError` 的说明按类别固定生成，例如 `source_format`、`run_not_found`、`invalid_file`、`invalid_trace`、`diff_limit`、`canceled`，避免把原始错误链、路径或业务值写入报告。`SuiteResult.MarshalJSON` 从有序 `cases` 派生 `counts` 和整体 `passed`。 [执行顺序](../../regression/suite.go) · [阶段分类](../../regression/trace.go)

## Agent 执行辅助（`agentscopetest/`）

```go
type ExecuteAgent func(context.Context, string, agentscope.Model, *agentscope.LegacyToolRegistry) (agentscope.Message, error)
func ReplayCase(ctx context.Context, baseline io.Reader, input string, compareConfig replay.ConfigComparer,
    tools []agentscope.ToolDefinition, rules *evaluate.RuleSet, execute ExecuteAgent,
    credentials ...string) (regression.CaseResult, error)
func RecordCase(ctx context.Context, options RecordOptions, execute ExecuteAgent,
    credentials ...string) (regression.CaseResult, recording.Snapshot, error)
func RequirePass(t testing.TB, result regression.CaseResult, err error)
```

`ReplayCase` 为每案加载原始快照并构造独立 Session，按当前定义注册 Replay 工具。重放通过后可使用原快照评估规则，`Evidence` 为 `replay_snapshot`。测试可在可能触发真实调用的 HTTP Transport 和工具 Executor 上装配已有 Tripwire。报告保留受保护的首个 Replay 偏离。

重放用例传入当前 Input、配置比较器和工具定义，由 `ReplayRun` 核对输入、配置、调用顺序与结果并检查游标耗尽。Input、Config、Request、调用顺序、剩余事件或结果偏离会返回 `failed`，同时保留 Go 错误，调用方可用 `errors.As` 读取 `ReplayError`。损坏文件、无效录制、Tripwire 和取消属于执行错误。若历史 Run 的 Agent 错误按原 Kind 与 Code 重现，严格重放仍可通过。重放后的规则使用历史快照中的业务事实和用量。 [重放实现](../../agentscopetest/replay.go) · [严格重放与保护测试](../../agentscopetest/helper_test.go)

`RecordOptions` 包含 `ID`、`Run`、`Model`、`Tools`、`Rules` 与可选 `Baseline`。`RecordCase` 为每案构造独立内存 Recorder，省略 ID 时自动生成，执行后返回原始快照供调用方选择导出。记录完整的预期 Agent 错误由规则判断。录制写入失败或调用方上下文结束时，Case 为 `error`。新录制的证据标为 `recorded_candidate`。 [重放](../../agentscopetest/replay.go) · [录制](../../agentscopetest/record.go)

```go
type RecordOptions struct {
    ID       string
    Run      recording.Run
    Model    agentscope.Model
    Tools    []agentscope.RegisteredTool
    Rules    *evaluate.RuleSet
    Baseline regression.LoadBaseline
}
```

`RecordCase` 用录制装饰器包裹传入的 Model 和每个注册工具，再调用 `recording.RecordRun`。读取到完整快照后执行规则与可选 Diff。规则失败仍返回原始快照，便于导出同一候选复现问题。`RequirePass` 同时检查 `result.Passed()` 和 Go 错误，在测试调用行输出 Case 的安全 JSON。测试可按返回值编写预期失败的用例。 [录制入口](../../agentscopetest/record.go) · [测试断言](../../agentscopetest/assert.go) · [可运行 Go 示例](../../test/integration/README.md#m24-回归测试)

## test 命令的数据源与报告

```bash
agentscope test --suite testdata/regression/suite.json --json
```

`runTest` 只接受 `--suite` 和可选 `--json`。配置文件经与 Eval 共用的 `readConfig` 读取，上限 16 MiB。快照相对路径从 Suite 文件所在目录计算。`NeedsMySQL()` 同时检查候选和基线，存在数据库来源时只装配一个 Reader。缺失或无效 DSN 返回 `2`。连接失败时保留该错误供数据库 Case 使用，本地快照 Case 继续执行。

CLI 按声明顺序输出。默认文本展开评估明细，并在有 Diff 时列出变化总数与首个分歧，JSON 保留完整结构。规则失败且报告成功返回 `1`，全部通过返回 `0`，非法配置返回 `2`，任何 Case 执行错误或写入失败返回 `3`。执行错误优先于规则失败。配置文件打不开时由 stderr 报告固定错误。 [CLI](../../cmd/agentscope/test.go) · [配置、混合来源与 I/O 测试](../../cmd/agentscope/test_test.go)

## 包位置

```text
regression/config.go、suite.go  — 严格 Suite 配置、规则组引用及按序执行
regression/json.go             — 字段白名单、重复键检查及嵌套配置原文保留
regression/trace.go、result.go  — 候选评估、延迟基线、比较、错误和汇总
agentscopetest/replay.go        — 加载原始快照、装配重放、保留首个偏离
agentscopetest/record.go        — 模型与工具录制、内存快照及规则检查
agentscopetest/assert.go        — 将 Case 报告关联到 Go 测试的调用位置
agentscopetest/errors.go        — 辅助函数错误分类与 CaseResult 错误转换
```
