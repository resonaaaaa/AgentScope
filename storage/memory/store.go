// Package memory provides an isolated, concurrency-safe SDK event store.
package memory

import (
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

type Store = recording.SDKMemory

var _ as.Recorder = (*Store)(nil)
var _ as.SnapshotReader = (*Store)(nil)

func New() *Store { return new(recording.InMemoryRecorder).SDK() }
