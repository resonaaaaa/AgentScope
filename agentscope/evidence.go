package agentscope

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Evidence is optional. A non-nil JSON value can explicitly carry null, false or zero.
type Evidence struct {
	Type string
	Data json.RawMessage
}

func JSONEvidence(raw json.RawMessage) *Evidence { return &Evidence{"json", bytes.Clone(raw)} }
func TextEvidence(text string) *Evidence         { b, _ := json.Marshal(text); return &Evidence{"text", b} }
func MessageEvidence(m Message) *Evidence        { b, _ := json.Marshal(m); return &Evidence{"message", b} }
func (v *Evidence) valid() bool {
	if v == nil {
		return true
	}
	if !json.Valid(v.Data) {
		return false
	}
	switch v.Type {
	case "json":
		return true
	case "text":
		return bytes.TrimSpace(v.Data)[0] == '"'
	case "message":
		var m Message
		return json.Unmarshal(v.Data, &m) == nil && m.Role != ""
	}
	return false
}
func (o RunOptions) valid() bool {
	return len(o.AgentType) <= 255 && len(o.AgentVersion) <= 255 && o.Input.valid() && (o.Config == nil || json.Valid(o.Config)) && strings.TrimSpace(o.AgentType) == o.AgentType && strings.TrimSpace(o.AgentVersion) == o.AgentVersion
}
