package replay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

// Mismatch describes the first deviation using safe summaries of the values.
type Mismatch struct {
	RunID    string
	Sequence uint64
	CallKind string
	Field    string
	Expected string
	Actual   string
}

// MatchModelRequest returns the first differing field in a model request.
func MatchModelRequest(runID string, sequence uint64, expected, actual agentscope.ModelRequest) *Mismatch {
	if diff := matchModelRequest(expected, actual); diff != nil {
		diff.RunID, diff.Sequence, diff.CallKind = runID, sequence, "model"
		return diff
	}
	return nil
}

func matchModelRequest(expected, actual agentscope.ModelRequest) *Mismatch {
	if diff := matchString("model", expected.Model, actual.Model); diff != nil {
		return diff
	}
	want, got := expected.Parameters, actual.Parameters
	if diff := matchNumber("parameters.temperature", want.Temperature, got.Temperature); diff != nil {
		return diff
	}
	if diff := matchNumber("parameters.top_p", want.TopP, got.TopP); diff != nil {
		return diff
	}
	if diff := matchNumber("parameters.max_tokens", want.MaxTokens, got.MaxTokens); diff != nil {
		return diff
	}
	if diff := matchString("parameters.tool_choice", want.ToolChoice, got.ToolChoice); diff != nil {
		return diff
	}
	if diff := matchLength("tools", len(expected.Tools), len(actual.Tools)); diff != nil {
		return diff
	}
	for i, want := range expected.Tools {
		got := actual.Tools[i]
		path := fmt.Sprintf("tools[%d]", i)
		if diff := matchString(path+".name", want.Name, got.Name); diff != nil {
			return diff
		}
		if diff := matchString(path+".description", want.Description, got.Description); diff != nil {
			return diff
		}
		if diff := matchJSON(path+".parameters", want.Parameters, got.Parameters, true); diff != nil {
			return diff
		}
	}
	if diff := matchLength("messages", len(expected.Messages), len(actual.Messages)); diff != nil {
		return diff
	}
	for i, want := range expected.Messages {
		if diff := matchMessage(fmt.Sprintf("messages[%d]", i), want, actual.Messages[i]); diff != nil {
			return diff
		}
	}
	return nil
}

// MatchToolCall compares a tool name followed by its JSON arguments.
func MatchToolCall(runID string, sequence uint64, expectedName string, expectedArgs json.RawMessage, actualName string, actualArgs json.RawMessage) *Mismatch {
	diff := matchString("tool_name", expectedName, actualName)
	if diff == nil {
		diff = matchJSON("arguments", expectedArgs, actualArgs, false)
	}
	if diff != nil {
		diff.RunID, diff.Sequence, diff.CallKind = runID, sequence, "tool"
	}
	return diff
}

func matchMessage(path string, expected, actual agentscope.Message) *Mismatch {
	if diff := matchString(path+".role", expected.Role, actual.Role); diff != nil {
		return diff
	}
	if diff := matchString(path+".content", expected.Content, actual.Content); diff != nil {
		return diff
	}
	if diff := matchString(path+".tool_call_id", expected.ToolCallID, actual.ToolCallID); diff != nil {
		return diff
	}
	if diff := matchLength(path+".tool_calls", len(expected.ToolCalls), len(actual.ToolCalls)); diff != nil {
		return diff
	}
	for i, want := range expected.ToolCalls {
		got := actual.ToolCalls[i]
		callPath := fmt.Sprintf("%s.tool_calls[%d]", path, i)
		if diff := matchString(callPath+".id", want.ID, got.ID); diff != nil {
			return diff
		}
		if diff := matchString(callPath+".name", want.Name, got.Name); diff != nil {
			return diff
		}
		if diff := matchJSON(callPath+".arguments", want.Arguments, got.Arguments, false); diff != nil {
			return diff
		}
	}
	return nil
}

func matchString[T ~string](field string, expected, actual T) *Mismatch {
	if expected == actual {
		return nil
	}
	return &Mismatch{Field: field, Expected: stringSummary(string(expected)), Actual: stringSummary(string(actual))}
}

func stringSummary(value string) string {
	// Length describes the difference without exposing any part of the value.
	return fmt.Sprintf("string (%d bytes)", len(value))
}

func matchLength(field string, expected, actual int) *Mismatch {
	if expected == actual {
		return nil
	}
	return &Mismatch{Field: field + ".length", Expected: fmt.Sprint(expected), Actual: fmt.Sprint(actual)}
}

func matchNumber[T int | float64](field string, expected, actual *T) *Mismatch {
	if expected == nil && actual == nil || expected != nil && actual != nil && *expected == *actual {
		return nil
	}
	return &Mismatch{Field: field, Expected: numberSummary(expected), Actual: numberSummary(actual)}
}

func numberSummary[T int | float64](value *T) string {
	if value == nil {
		return "unset"
	}
	return fmt.Sprint(*value)
}

func matchJSON(field string, expected, actual json.RawMessage, optional bool) *Mismatch {
	want, wantSummary, wantValid := decodeJSON(expected, optional)
	got, gotSummary, gotValid := decodeJSON(actual, optional)
	if wantValid && gotValid && reflect.DeepEqual(want, got) {
		return nil
	}
	return &Mismatch{Field: field, Expected: wantSummary, Actual: gotSummary}
}

func decodeJSON(data json.RawMessage, optional bool) (value any, summary string, valid bool) {
	if optional && len(data) == 0 {
		return struct{}{}, "unset", true
	}
	if !json.Valid(data) {
		return nil, "invalid JSON", false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, "invalid JSON", false
	}
	// Summaries use only the root type and size. JSON keys and values may contain secrets.
	switch v := value.(type) {
	case map[string]any:
		summary = fmt.Sprintf("JSON object (%d fields)", len(v))
	case []any:
		summary = fmt.Sprintf("JSON array (%d items)", len(v))
	case string:
		summary = stringSummary(v)
	case json.Number:
		summary = "JSON number"
	case bool:
		summary = "JSON boolean"
	case nil:
		summary = "JSON null"
	}
	return value, summary, true
}
