package agentscope

import (
	"encoding/json"
	"time"
)

// EventFailure retains the historical failure classification without executing it.
type EventFailure struct {
	Stage FailureStage
	Kind  ErrorKind
	Code  string
}

// EventView contains unredacted evidence. Fields apply only to their event kind.
type EventView struct {
	EventID, RunID, CallID, Kind  string
	Sequence                      uint64
	At                            time.Time
	Options                       *RunOptions
	Outcome                       *RunOutcome
	ModelKey                      ModelInvocationKey
	ToolKey                       ToolInvocationKey
	Origin                        ToolCallOrigin
	SourceModelCallID, ToolCallID string
	Stream                        bool
	Request                       *ModelRequest
	Chunk                         *Chunk
	Response                      *ModelResponse
	Name                          string
	Arguments                     json.RawMessage
	Result                        *ToolResult
	Failure                       *EventFailure
}

// ReadEvents validates the whole history before returning independent, ordered
// values. As with ValidateEvents, the caller must not mutate events during the call.
func ReadEvents(runID string, events []ExecutionEvent) ([]EventView, error) {
	history, err := indexHistory(runID, events)
	if err != nil {
		return nil, err
	}
	// The index and all values decoded into it belong exclusively to this call.
	calls := make(map[string]*historicalCall, len(history.calls))
	for _, c := range history.calls {
		calls[c.id] = c
	}
	out := make([]EventView, len(events))
	for i, e := range events {
		v := EventView{EventID: e.EventID, RunID: e.RunID, CallID: e.CallID, Kind: e.Kind, Sequence: e.Sequence, At: e.At}
		c := calls[e.CallID]
		switch e.Kind {
		case EventRunStarted:
			v.Options = new(RunOptions)
			if !decode(e.Payload, v.Options) {
				return nil, ErrReplayIntegrity
			}
		case EventRunFinished:
			v.Outcome = new(RunOutcome)
			if !decode(e.Payload, v.Outcome) {
				return nil, ErrReplayIntegrity
			}
		case EventModelCallStarted:
			v.ModelKey = ModelInvocationKey(c.start.Identity.Key)
			v.Stream = c.start.Stream
			v.Request = c.start.Request
		case EventToolCallStarted:
			id := c.start.Identity
			v.ToolKey = ToolInvocationKey(id.Key)
			v.Origin = id.Origin
			v.SourceModelCallID = id.SourceModelCallID
			v.ToolCallID = id.ToolCallID
			v.Name = c.start.Name
			v.Arguments = c.start.Arguments
		case EventModelStreamChunk:
			v.Chunk = &c.chunks[0]
			c.chunks = c.chunks[1:]
		case EventModelCallFinished, EventToolCallFinished:
			v.Response = c.end.Response
			v.Result = c.end.Result
			if f := c.end.Failure; f != nil {
				v.Failure = &EventFailure{Stage: f.Stage, Kind: f.Kind, Code: f.Code}
			}
		}
		out[i] = v
	}
	return out, nil
}
