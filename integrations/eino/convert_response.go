package eino

import (
	"fmt"

	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

func checkFinishReason(reason as.FinishReason) error {
	switch reason {
	case "", as.FinishReasonStop, as.FinishReasonLength, as.FinishReasonToolCall:
		return nil
	default:
		return fmt.Errorf("%w: %w: finish reason %q", ErrConversion, ErrInvalidMetadata, reason)
	}
}

func checkUsage(usage *as.Usage) error {
	if usage != nil && (usage.PromptTokens < 0 || usage.CompletionTokens < 0 || usage.TotalTokens < 0) {
		return fmt.Errorf("%w: %w: negative token usage", ErrConversion, ErrInvalidMetadata)
	}
	return nil
}

func ToAgentScopeResponse(msg *schema.Message) (as.ModelResponse, error) {
	converted, err := ToAgentScopeMessage(msg)
	if err != nil {
		return as.ModelResponse{}, err
	}
	if converted.Role != as.RoleAssistant {
		return as.ModelResponse{}, fmt.Errorf("%w: %w: response must be assistant", ErrConversion, ErrUnsupportedMessage)
	}
	reason, usage, err := responseMetadata(msg.ResponseMeta)
	if err != nil {
		return as.ModelResponse{}, err
	}
	return as.ModelResponse{Message: converted, FinishReason: reason, Usage: usage}, nil
}

func responseMetadata(meta *schema.ResponseMeta) (as.FinishReason, *as.Usage, error) {
	if meta == nil {
		return "", nil, nil
	}
	reason := as.FinishReason(meta.FinishReason)
	if err := checkFinishReason(reason); err != nil {
		return "", nil, err
	}
	if meta.LogProbs != nil {
		return "", nil, fmt.Errorf("%w: %w: log probabilities", ErrConversion, ErrInvalidMetadata)
	}
	usage := meta.Usage
	if usage == nil {
		return reason, nil, nil
	}
	if usage.PromptTokenDetails != (schema.PromptTokenDetails{}) || usage.CompletionTokensDetails != (schema.CompletionTokensDetails{}) {
		return "", nil, fmt.Errorf("%w: %w: token details", ErrConversion, ErrInvalidMetadata)
	}
	tokens := &as.Usage{PromptTokens: usage.PromptTokens, CompletionTokens: usage.CompletionTokens, TotalTokens: usage.TotalTokens}
	if err := checkUsage(tokens); err != nil {
		return "", nil, err
	}
	return reason, tokens, nil
}

func ToEinoResponse(response as.ModelResponse) (*schema.Message, error) {
	if response.Message.Role != as.RoleAssistant {
		return nil, fmt.Errorf("%w: %w: response must be assistant", ErrConversion, ErrUnsupportedMessage)
	}
	msg, err := ToEinoMessage(response.Message)
	if err != nil {
		return nil, err
	}
	msg.ResponseMeta, err = einoMetadata(response.FinishReason, response.Usage)
	if err != nil {
		return nil, err
	}
	return msg, nil
}

func einoMetadata(reason as.FinishReason, usage *as.Usage) (*schema.ResponseMeta, error) {
	if err := checkFinishReason(reason); err != nil {
		return nil, err
	}
	if err := checkUsage(usage); err != nil {
		return nil, err
	}
	if reason == "" && usage == nil {
		return nil, nil
	}
	meta := &schema.ResponseMeta{FinishReason: string(reason)}
	if usage != nil {
		meta.Usage = &schema.TokenUsage{PromptTokens: usage.PromptTokens, CompletionTokens: usage.CompletionTokens, TotalTokens: usage.TotalTokens}
	}
	return meta, nil
}
