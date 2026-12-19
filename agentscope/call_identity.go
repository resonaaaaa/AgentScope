package agentscope

type identity struct {
	Kind              string
	Origin            ToolCallOrigin
	Key               string
	SourceModelCallID string
	ToolCallID        string
}
