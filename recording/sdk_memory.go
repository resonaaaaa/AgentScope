package recording

import (
	"bytes"
	"context"
	"slices"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

// SDKMemory shares the owner's synchronization and keeps versioned SDK events
// separate from legacy run snapshots.
type SDKMemory struct{ owner *InMemoryRecorder }
type sdkRun struct {
	events []agentscope.ExecutionEvent
	ids    map[string]bool
}

func (r *InMemoryRecorder) SDK() *SDKMemory { return &SDKMemory{r} }

func SameSDKEvent(a, b agentscope.ExecutionEvent) bool {
	return a.EventID == b.EventID && a.RunID == b.RunID && a.CallID == b.CallID && a.Kind == b.Kind && a.At.Equal(b.At) && a.Sequence == b.Sequence && bytes.Equal(a.Payload, b.Payload)
}
func (m *SDKMemory) Append(ctx context.Context, e agentscope.ExecutionEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r := m.owner
	if err := agentscope.ValidateEvent(e); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sdk == nil {
		r.sdk = make(map[string]*sdkRun)
	}
	run := r.sdk[e.RunID]
	if run == nil {
		run = &sdkRun{ids: map[string]bool{}}
	}
	events := run.events
	if e.Sequence > 0 && e.Sequence <= uint64(len(events)) && SameSDKEvent(events[e.Sequence-1], e) {
		return nil
	}
	if run.ids[e.EventID] || e.Sequence != uint64(len(events))+1 || len(events) > 0 && events[len(events)-1].Kind == agentscope.EventRunFinished {
		return agentscope.ErrRecordingIntegrity
	}
	e.Payload = slices.Clone(e.Payload)
	run.events = append(events, e)
	run.ids[e.EventID] = true
	r.sdk[e.RunID] = run
	return nil
}
func (m *SDKMemory) Snapshot(ctx context.Context, id string) ([]agentscope.ExecutionEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r := m.owner
	r.mu.Lock()
	run := r.sdk[id]
	if run == nil {
		r.mu.Unlock()
		return nil, ErrRunNotFound
	}
	events := slices.Clone(run.events)
	r.mu.Unlock()
	if err := agentscope.ValidateEvents(id, events); err != nil {
		return nil, err
	}
	for i, e := range events {
		events[i].Payload = slices.Clone(e.Payload)
	}
	return events, nil
}
