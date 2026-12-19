package snapshotfile

import (
	"encoding/json"
	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"time"
)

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

func toRunDTO(v recording.Run) runDTO {
	return runDTO{
		ID:              v.ID,
		AgentType:       v.AgentType,
		AgentVersion:    v.AgentVersion,
		Input:           v.Input,
		Config:          v.Config,
		Status:          v.Status,
		RecordingStatus: v.RecordingStatus,
		Output:          convertPtr(v.Output, toMessageDTO),
		Error:           convertPtr(v.Error, toErrorDTO),
		RecordingError:  convertPtr(v.RecordingError, toErrorDTO),
		StartedAt:       v.StartedAt.UTC(),
		FinishedAt:      utcPointer(v.FinishedAt),
	}
}

func fromRunDTO(v runDTO) recording.Run {
	return recording.Run{
		ID:              v.ID,
		AgentType:       v.AgentType,
		AgentVersion:    v.AgentVersion,
		Input:           v.Input,
		Config:          v.Config,
		Status:          v.Status,
		RecordingStatus: v.RecordingStatus,
		Output:          convertPtr(v.Output, fromMessageDTO),
		Error:           convertPtr(v.Error, fromErrorDTO),
		RecordingError:  convertPtr(v.RecordingError, fromErrorDTO),
		StartedAt:       v.StartedAt,
		FinishedAt:      v.FinishedAt,
	}
}

type messageDTO struct {
	Role       agentscope.Role `json:"role"`
	Content    string          `json:"content,omitempty"`
	ToolCalls  []toolCallDTO   `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

func toMessageDTO(v agentscope.Message) messageDTO {
	return messageDTO{
		Role:       v.Role,
		Content:    v.Content,
		ToolCalls:  convertSlice(v.ToolCalls, toToolCallDTO),
		ToolCallID: v.ToolCallID,
	}
}

func fromMessageDTO(v messageDTO) agentscope.Message {
	return agentscope.Message{
		Role:       v.Role,
		Content:    v.Content,
		ToolCalls:  convertSlice(v.ToolCalls, fromToolCallDTO),
		ToolCallID: v.ToolCallID,
	}
}

type toolCallDTO struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func toToolCallDTO(v agentscope.ToolCall) toolCallDTO {
	return toolCallDTO{
		ID:        v.ID,
		Name:      v.Name,
		Arguments: v.Arguments,
	}
}

func fromToolCallDTO(v toolCallDTO) agentscope.ToolCall {
	return agentscope.ToolCall{
		ID:        v.ID,
		Name:      v.Name,
		Arguments: v.Arguments,
	}
}

type toolDefinitionDTO struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

func toToolDefinitionDTO(v agentscope.ToolDefinition) toolDefinitionDTO {
	return toolDefinitionDTO{
		Name:        v.Name,
		Description: v.Description,
		Parameters:  v.Parameters,
	}
}

func fromToolDefinitionDTO(v toolDefinitionDTO) agentscope.ToolDefinition {
	return agentscope.ToolDefinition{
		Name:        v.Name,
		Description: v.Description,
		Parameters:  v.Parameters,
	}
}

type requestDTO struct {
	Model      string              `json:"model"`
	Messages   []messageDTO        `json:"messages"`
	Tools      []toolDefinitionDTO `json:"tools,omitempty"`
	Parameters parametersDTO       `json:"parameters"`
}

func toRequestDTO(v agentscope.ModelRequest) requestDTO {
	return requestDTO{
		Model:      v.Model,
		Messages:   convertSlice(v.Messages, toMessageDTO),
		Tools:      convertSlice(v.Tools, toToolDefinitionDTO),
		Parameters: toParametersDTO(v.Parameters),
	}
}

func fromRequestDTO(v requestDTO) agentscope.ModelRequest {
	return agentscope.ModelRequest{
		Model:      v.Model,
		Messages:   convertSlice(v.Messages, fromMessageDTO),
		Tools:      convertSlice(v.Tools, fromToolDefinitionDTO),
		Parameters: fromParametersDTO(v.Parameters),
	}
}

type parametersDTO struct {
	Temperature *float64              `json:"temperature,omitempty"`
	TopP        *float64              `json:"top_p,omitempty"`
	MaxTokens   *int                  `json:"max_tokens,omitempty"`
	ToolChoice  agentscope.ToolChoice `json:"tool_choice,omitempty"`
}

func toParametersDTO(v agentscope.ModelParameters) parametersDTO {
	return parametersDTO{
		Temperature: v.Temperature,
		TopP:        v.TopP,
		MaxTokens:   v.MaxTokens,
		ToolChoice:  v.ToolChoice,
	}
}

func fromParametersDTO(v parametersDTO) agentscope.ModelParameters {
	return agentscope.ModelParameters{
		Temperature: v.Temperature,
		TopP:        v.TopP,
		MaxTokens:   v.MaxTokens,
		ToolChoice:  v.ToolChoice,
	}
}

type responseDTO struct {
	Message      messageDTO              `json:"message"`
	FinishReason agentscope.FinishReason `json:"finish_reason"`
	Usage        *usageDTO               `json:"usage,omitempty"`
}

func toResponseDTO(v agentscope.ModelResponse) responseDTO {
	return responseDTO{
		Message:      toMessageDTO(v.Message),
		FinishReason: v.FinishReason,
		Usage:        convertPtr(v.Usage, toUsageDTO),
	}
}

func fromResponseDTO(v responseDTO) agentscope.ModelResponse {
	return agentscope.ModelResponse{
		Message:      fromMessageDTO(v.Message),
		FinishReason: v.FinishReason,
		Usage:        convertPtr(v.Usage, fromUsageDTO),
	}
}

type usageDTO struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

func toUsageDTO(v agentscope.Usage) usageDTO {
	return usageDTO{
		PromptTokens:     v.PromptTokens,
		CompletionTokens: v.CompletionTokens,
		TotalTokens:      v.TotalTokens,
	}
}

func fromUsageDTO(v usageDTO) agentscope.Usage {
	return agentscope.Usage{
		PromptTokens:     v.PromptTokens,
		CompletionTokens: v.CompletionTokens,
		TotalTokens:      v.TotalTokens,
	}
}

type errorDTO struct {
	Kind    agentscope.ErrorKind `json:"kind"`
	Code    string               `json:"code,omitempty"`
	Message string               `json:"message"`
}

func toErrorDTO(v recording.RecordedError) errorDTO {
	return errorDTO{
		Kind:    v.Kind,
		Code:    v.Code,
		Message: v.Message,
	}
}

func fromErrorDTO(v errorDTO) recording.RecordedError {
	return recording.RecordedError{
		Kind:    v.Kind,
		Code:    v.Code,
		Message: v.Message,
	}
}

func convertPtr[A, B any](v *A, convert func(A) B) *B {
	if v == nil {
		return nil
	}
	result := convert(*v)
	return &result
}

func convertSlice[A, B any](v []A, convert func(A) B) []B {
	result := make([]B, len(v))
	for i := range v {
		result[i] = convert(v[i])
	}
	return result
}

func utcPointer(v *time.Time) *time.Time {
	return convertPtr(v, func(t time.Time) time.Time { return t.UTC() })
}

type eventDTO struct {
	RunID    string              `json:"run_id"`
	Sequence uint64              `json:"sequence"`
	Kind     recording.EventKind `json:"kind"`
	CallID   string              `json:"call_id,omitempty"`
	At       time.Time           `json:"at"`
	Payload  json.RawMessage     `json:"payload"`
}

// The kind-specific key set is validated before this union is decoded.
type eventPayloadDTO struct {
	ModelInput  *requestDTO     `json:"model_input,omitempty"`
	ModelOutput *responseDTO    `json:"model_output,omitempty"`
	ToolName    string          `json:"tool_name,omitempty"`
	ToolInput   json.RawMessage `json:"tool_input,omitempty"`
	ToolOutput  json.RawMessage `json:"tool_output,omitempty"`
	Output      *messageDTO     `json:"output,omitempty"`
	Error       *errorDTO       `json:"error,omitempty"`
}

func toEventDTO(event recording.ExecutionEvent) (eventDTO, error) {
	payload, err := json.Marshal(eventPayloadDTO{
		ModelInput: convertPtr(event.ModelInput, toRequestDTO), ModelOutput: convertPtr(event.ModelOutput, toResponseDTO),
		ToolName: event.ToolName, ToolInput: event.ToolInput, ToolOutput: event.ToolOutput,
		Output: convertPtr(event.Output, toMessageDTO), Error: convertPtr(event.Error, toErrorDTO),
	})
	return eventDTO{RunID: event.RunID, Sequence: event.Sequence, Kind: event.Kind, CallID: event.CallID, At: event.At.UTC(), Payload: payload}, err
}

func fromEventDTO(event eventDTO) (recording.ExecutionEvent, error) {
	if err := checkEventPayload(event.Kind, event.Payload); err != nil {
		return recording.ExecutionEvent{}, err
	}
	var data eventPayloadDTO
	if err := json.Unmarshal(event.Payload, &data); err != nil {
		return recording.ExecutionEvent{}, err
	}
	return recording.ExecutionEvent{
		RunID: event.RunID, Sequence: event.Sequence, Kind: event.Kind, CallID: event.CallID, At: event.At,
		ModelInput: convertPtr(data.ModelInput, fromRequestDTO), ModelOutput: convertPtr(data.ModelOutput, fromResponseDTO),
		ToolName: data.ToolName, ToolInput: data.ToolInput, ToolOutput: data.ToolOutput,
		Output: convertPtr(data.Output, fromMessageDTO), Error: convertPtr(data.Error, fromErrorDTO),
	}, nil
}

type payloadDTO struct {
	Run        runDTO              `json:"run"`
	Events     []eventDTO          `json:"events"`
	Diagnostic *DiagnosticMetadata `json:"diagnostic,omitempty"`
}
