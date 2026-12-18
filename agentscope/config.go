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
	ReplaySourceRunID string
	Metadata          map[string]json.RawMessage
}
