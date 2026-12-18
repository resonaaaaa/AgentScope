package agentscope

import (
	"bytes"
	"encoding/json"
)

func encoded(kind string, v any) ExecutionEvent {
	data, err := json.Marshal(v)
	if err != nil {
		return ExecutionEvent{}
	}
	return ExecutionEvent{Kind: kind, Payload: data}
}
func sameResult(a, b callEnd) bool {
	return bytes.Equal(encoded("", a).Payload, encoded("", b).Payload)
}

// SDK payloads are emitted in a canonical representation. Reject unknown,
// duplicate and missing fields, including nested ones, on import.
func decode(data []byte, v any) bool {
	if json.Unmarshal(data, v) != nil {
		return false
	}
	encoded, err := json.Marshal(v)
	return err == nil && bytes.Equal(data, encoded)
}
