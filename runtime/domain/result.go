package domain

import (
	"encoding/json"
	"time"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
)

const MaxResultBytes = 1 << 20

// NormalizeResult preserves numeric literals and rejects duplicate object keys.
func NormalizeResult(input json.RawMessage) (json.RawMessage, bool) {
	if len(input) > MaxResultBytes || !utf8.Valid(input) {
		return nil, false
	}
	value, ok := jsonvalue.Parse(input, false)
	if !ok {
		return nil, false
	}
	raw, err := json.Marshal(value)
	return raw, err == nil && len(raw) <= MaxResultBytes
}

const (
	BindRun       Action = "run"
	Complete      Action = "complete"
	Fail          Action = "fail"
	ConfirmCancel Action = "cancel"
)

type Submission struct {
	FencingToken uint64          `json:"fencing_token"`
	RunID        string          `json:"run_id,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
	Failure      *Failure        `json:"error,omitempty"`
}

type Failure struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

type TaskResult struct {
	TaskID    string          `json:"task_id"`
	AttemptID string          `json:"attempt_id"`
	Result    json.RawMessage `json:"result"`
	CreatedAt time.Time       `json:"created_at"`
}
