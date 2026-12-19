package agentscope

type callStart struct {
	Identity  identity
	Request   *ModelRequest
	Stream    bool
	Name      string
	Arguments []byte
}
type callEnd struct {
	Identity  identity
	Response  *ModelResponse
	Arguments [][]byte
	Result    *ToolResult
	Failure   *recordedFailure
}
