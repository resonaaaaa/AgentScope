package agentscope

import (
	"encoding/json"
)

type Mode string

const (
	ModeLive   Mode = "live"
	ModeRecord Mode = "record"
	ModeReplay Mode = "replay"
)

type ScopeConfig struct {
	Mode           Mode
	Recorder       Recorder
	SnapshotReader SnapshotReader
	ToolRegistry   *ToolRegistry
}

type RunOptions struct {
	AgentType         string          `json:",omitempty"`
	AgentVersion      string          `json:",omitempty"`
	Input             *Evidence       `json:",omitempty"`
	Config            json.RawMessage `json:",omitempty"`
	StrictReplay      bool            `json:"-"`
	ReplaySourceRunID string
	Metadata          map[string]json.RawMessage
}
