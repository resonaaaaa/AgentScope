package recording

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

type EventKind string

const (
	EventRunStarted        EventKind = "run_started"
	EventModelCallStarted  EventKind = "model_call_started"
	EventModelCallFinished EventKind = "model_call_finished"
	EventToolCallStarted   EventKind = "tool_call_started"
	EventToolCallFinished  EventKind = "tool_call_finished"
	EventRunFinished       EventKind = "run_finished"
)

// ExecutionEvent records one immutable fact at a call boundary.
type ExecutionEvent struct {
	RunID       string                    `json:"run_id"`
	Sequence    uint64                    `json:"sequence"`
	Kind        EventKind                 `json:"kind"`
	CallID      string                    `json:"call_id,omitempty"`
	At          time.Time                 `json:"at"`
	ModelInput  *agentscope.ModelRequest  `json:"model_input,omitempty"`
	ModelOutput *agentscope.ModelResponse `json:"model_output,omitempty"`
	ToolName    string                    `json:"tool_name,omitempty"`
	ToolInput   json.RawMessage           `json:"tool_input,omitempty"`
	ToolOutput  json.RawMessage           `json:"tool_output,omitempty"`
	Output      *agentscope.Message       `json:"output,omitempty"`
	Error       *RecordedError            `json:"error,omitempty"`
}

// Validate checks the required payload for this event kind.
func (e ExecutionEvent) Validate() error {
	if !validName(e.RunID) || e.Sequence == 0 || e.At.IsZero() {
		return errors.New("event requires run ID, sequence, and time")
	}
	switch e.Kind {
	case EventRunStarted:
		if e.CallID != "" || e.ModelInput != nil || e.ModelOutput != nil || e.ToolName != "" || len(e.ToolInput) != 0 || len(e.ToolOutput) != 0 || e.Output != nil || e.Error != nil {
			return errors.New("run started has unexpected payload")
		}
	case EventModelCallStarted:
		if !validName(e.CallID) || e.ModelInput == nil || e.ModelOutput != nil || e.ToolName != "" || len(e.ToolInput) != 0 || len(e.ToolOutput) != 0 || e.Output != nil || e.Error != nil {
			return errors.New("invalid model started payload")
		}
	case EventModelCallFinished:
		if !validName(e.CallID) || (e.ModelOutput == nil) == (e.Error == nil) || e.ModelInput != nil || e.ToolName != "" || len(e.ToolInput) != 0 || len(e.ToolOutput) != 0 || e.Output != nil {
			return errors.New("invalid model finished payload")
		}
	case EventToolCallStarted:
		if !validName(e.CallID) || !validName(e.ToolName) || !json.Valid(e.ToolInput) || !bytes.HasPrefix(bytes.TrimSpace(e.ToolInput), []byte("{")) || e.ModelInput != nil || e.ModelOutput != nil || len(e.ToolOutput) != 0 || e.Output != nil || e.Error != nil {
			return errors.New("invalid tool started payload")
		}
	case EventToolCallFinished:
		if !validName(e.CallID) || !validName(e.ToolName) || (len(e.ToolOutput) == 0) == (e.Error == nil) || (len(e.ToolOutput) != 0 && !json.Valid(e.ToolOutput)) || e.ModelInput != nil || e.ModelOutput != nil || len(e.ToolInput) != 0 || e.Output != nil {
			return errors.New("invalid tool finished payload")
		}
	case EventRunFinished:
		if (e.Output == nil) == (e.Error == nil) || e.CallID != "" || e.ModelInput != nil || e.ModelOutput != nil || e.ToolName != "" || len(e.ToolInput) != 0 || len(e.ToolOutput) != 0 {
			return errors.New("invalid run finished payload")
		}
	default:
		return fmt.Errorf("unknown event kind %q", e.Kind)
	}
	if e.Error != nil && (e.Error.Kind == "" || e.Error.Message == "") {
		return errors.New("event error requires kind and message")
	}
	return nil
}
