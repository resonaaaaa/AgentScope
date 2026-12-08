package snapshotfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

type check func(json.RawMessage) error

// object checks keys before typed decoding can normalize their case or overwrite duplicates.
func object(data json.RawMessage, required, optional string, nested map[string]check) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("expected object")
	}
	fields := make(map[string]json.RawMessage)
	allowed := make(map[string]bool)
	for _, key := range strings.Fields(required + " " + optional) {
		allowed[key] = true
	}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok || !allowed[key] {
			return nil, errors.New("unknown or incorrectly cased field")
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate field %s", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		if fn := nested[key]; fn != nil {
			if err := fn(value); err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
		} else if bytes.Equal(value, []byte("null")) {
			return nil, fmt.Errorf("%s must not be null", key)
		}
		fields[key] = value
	}
	if _, err := decoder.Token(); err != nil || !json.Valid(data) {
		return nil, errors.New("invalid object or trailing JSON")
	}
	for _, key := range strings.Fields(required) {
		if _, ok := fields[key]; !ok {
			return nil, fmt.Errorf("missing field %s", key)
		}
	}
	return fields, nil
}

func shape(required, optional string, nested map[string]check) check {
	return func(data json.RawMessage) error {
		_, err := object(data, required, optional, nested)
		return err
	}
}

// array checks that the data is a JSON array and applies the element check to each entry.
func array(element check) check {
	return func(data json.RawMessage) error {
		var entries []json.RawMessage
		if len(data) == 0 || data[0] != '[' || json.Unmarshal(data, &entries) != nil {
			return errors.New("expected array")
		}
		for i, e := range entries {
			if err := element(e); err != nil {
				return fmt.Errorf("index %d: %w", i, err)
			}
		}
		return nil
	}
}

func rawValue(json.RawMessage) error { return nil }

func rawObject(data json.RawMessage) error {
	if len(data) == 0 || data[0] != '{' {
		return errors.New("expected JSON object")
	}
	return nil
}

var rfc3339Time = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]+)?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$")

func timeValue(data json.RawMessage) error {
	var value string
	if json.Unmarshal(data, &value) != nil || !rfc3339Time.MatchString(value) {
		return errors.New("expected RFC3339 time with a time zone")
	}
	return nil
}

var (
	checkMessage = shape("role", "content tool_call_id tool_calls", map[string]check{
		"role":       enumString("system", "user", "assistant", "tool"),
		"tool_calls": array(shape("id name arguments", "", map[string]check{"arguments": rawValue})),
	})
	checkRequest = shape("model messages parameters", "tools", map[string]check{
		"messages": array(checkMessage),
		"parameters": shape("", "temperature top_p max_tokens tool_choice", map[string]check{
			"tool_choice": enumString(string(agentscope.ToolChoiceNone), string(agentscope.ToolChoiceAuto), string(agentscope.ToolChoiceRequired)),
		}),
		"tools": array(shape("name description", "parameters", map[string]check{"parameters": rawValue})),
	})
	checkResponse = shape("message finish_reason", "usage", map[string]check{
		"message":       checkMessage,
		"finish_reason": enumString(string(agentscope.FinishReasonStop), string(agentscope.FinishReasonToolCall), string(agentscope.FinishReasonLength)),
		"usage":         shape("prompt_tokens completion_tokens total_tokens", "", nil),
	})
	checkError = shape("kind message", "code", nil)
	checkRun   = shape("id agent_type agent_version input status recording_status started_at", "config output error recording_error finished_at", map[string]check{
		"config": rawValue, "output": checkMessage, "error": checkError, "recording_error": checkError, "started_at": timeValue, "finished_at": timeValue,
	})
	checkProcessedPath = shape("target path", "", nil)
	checkMetadata      = shape("policy_version max_text_bytes redacted_paths truncated_paths", "", map[string]check{
		"redacted_paths": array(checkProcessedPath), "truncated_paths": array(checkProcessedPath),
	})
)

func enumString(values ...string) check {
	return func(raw json.RawMessage) error {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		for _, candidate := range values {
			if value == candidate {
				return nil
			}
		}
		return errors.New("unknown enum value")
	}
}

// checkEvent checks that the event has the required fields and that call_id is present only for call events.
func checkEvent(data json.RawMessage) error {
	fields, err := object(data, "run_id sequence kind at payload", "call_id", map[string]check{"at": timeValue})
	if err != nil {
		return err
	}
	var kind recording.EventKind
	if err := json.Unmarshal(fields["kind"], &kind); err != nil {
		return err
	}
	_, hasCall := fields["call_id"]
	if hasCall == (kind == recording.EventRunStarted || kind == recording.EventRunFinished) {
		return errors.New("call_id must appear only on call events")
	}
	return nil
}

// checkEventPayload checks that the payload has the required fields for the event kind.
func checkEventPayload(kind recording.EventKind, data json.RawMessage) error {
	switch kind {
	case recording.EventRunStarted:
		return shape("", "", nil)(data)
	case recording.EventModelCallStarted:
		return shape("model_input", "", map[string]check{"model_input": checkRequest})(data)
	case recording.EventToolCallStarted:
		return shape("tool_name tool_input", "", map[string]check{"tool_input": rawObject})(data)
	case recording.EventModelCallFinished:
		return outcome(data, "", "model_output", checkResponse)
	case recording.EventToolCallFinished:
		return outcome(data, "tool_name", "tool_output", rawValue)
	case recording.EventRunFinished:
		return outcome(data, "", "output", checkMessage)
	default:
		return errors.New("unknown event kind")
	}
}

func outcome(data json.RawMessage, required, result string, checkResult check) error {
	fields, err := object(data, required, result+" error", map[string]check{result: checkResult, "error": checkError})
	if err != nil {
		return err
	}
	if (fields[result] == nil) == (fields["error"] == nil) {
		return errors.New("expected exactly one result or error")
	}
	return nil
}
