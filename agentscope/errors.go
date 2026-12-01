package agentscope

// ErrorKind groups failures across AgentScope boundaries.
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

// SemanticError exposes a stable kind and code without relying on error text.
type SemanticError interface {
	error
	ErrorKind() ErrorKind
	ErrorCode() string
}
