// Package trace projects validated historical events without invoking an agent.
// Values contain unredacted evidence and must not be serialized directly for display.
package trace

import (
	"encoding/json"
	"time"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
)

type Position struct {
	Sequence uint64
	At       time.Time
	EventID  string
}
type Frame struct {
	Position
	Chunk as.Chunk
}
type Step struct {
	Kind, CallID                  string
	Start                         Position
	End                           *Position
	Request                       *as.ModelRequest
	Response                      *as.ModelResponse
	ModelKey                      as.ModelInvocationKey
	Stream                        bool
	Frames                        []Frame
	Origin                        as.ToolCallOrigin
	ToolKey                       as.ToolInvocationKey
	SourceModelCallID, ToolCallID string
	DeclarationIndex              *int
	Name                          string
	Arguments, Output             json.RawMessage
	BusinessError                 *as.ToolError
	Failure                       *as.EventFailure
	LegacyError                   *recording.RecordedError
}

type Trace struct {
	Version int
	RunID   string
	Start   Position
	End     *Position
	Legacy  *recording.Run
	Options *as.RunOptions
	Outcome *as.RunOutcome
	Steps   []Step
}

// FromSnapshot preserves the v1 recording status independently of the run status.
func FromSnapshot(snapshot recording.Snapshot) (Trace, error) {
	if err := snapshot.Validate(); err != nil {
		return Trace{}, err
	}
	run := snapshot.Run.Clone()
	tr := Trace{Version: 1, RunID: run.ID, Legacy: &run}
	calls := map[string]int{}
	for _, event := range snapshot.Events {
		e := event.Clone()
		pos := Position{Sequence: e.Sequence, At: e.At}
		switch e.Kind {
		case recording.EventRunStarted:
			tr.Start = pos
		case recording.EventRunFinished:
			tr.End = &pos
		case recording.EventModelCallStarted, recording.EventToolCallStarted:
			kind := "model"
			if e.Kind == recording.EventToolCallStarted {
				kind = "tool"
			}
			calls[e.CallID] = len(tr.Steps)
			tr.Steps = append(tr.Steps, Step{Kind: kind, CallID: e.CallID, Start: pos, Request: e.ModelInput, Name: e.ToolName, Arguments: e.ToolInput})
		case recording.EventModelCallFinished, recording.EventToolCallFinished:
			s := &tr.Steps[calls[e.CallID]]
			s.End = &pos
			s.Response = e.ModelOutput
			s.Output = e.ToolOutput
			s.LegacyError = e.Error
		}
	}
	return tr, nil
}

// FromEvents keeps declaration order, start order and completion order distinct.
func FromEvents(runID string, events []as.ExecutionEvent) (Trace, error) {
	views, err := as.ReadEvents(runID, events)
	if err != nil {
		return Trace{}, err
	}
	tr := Trace{Version: 2, RunID: runID}
	calls := map[string]int{}
	for _, e := range views {
		p := Position{Sequence: e.Sequence, At: e.At, EventID: e.EventID}
		switch e.Kind {
		case as.EventRunStarted:
			tr.Start = p
			tr.Options = e.Options
		case as.EventRunFinished:
			tr.End = &p
			tr.Outcome = e.Outcome
		case as.EventModelCallStarted, as.EventToolCallStarted:
			s := Step{Kind: "model", CallID: e.CallID, Start: p, Request: e.Request, ModelKey: e.ModelKey, Stream: e.Stream}
			if e.Kind == as.EventToolCallStarted {
				s.Kind = "tool"
				s.Origin = e.Origin
				s.ToolKey = e.ToolKey
				s.Name = e.Name
				s.Arguments = e.Arguments
				s.SourceModelCallID = e.SourceModelCallID
				s.ToolCallID = e.ToolCallID
				if e.Origin == as.ToolCallOriginModel {
					parent := tr.Steps[calls[e.SourceModelCallID]]
					for i, c := range parent.Response.Message.ToolCalls {
						if c.ID == e.ToolCallID {
							s.DeclarationIndex = &i
							break
						}
					}
				}
			}
			calls[e.CallID] = len(tr.Steps)
			tr.Steps = append(tr.Steps, s)
		case as.EventModelStreamChunk:
			s := &tr.Steps[calls[e.CallID]]
			s.Frames = append(s.Frames, Frame{p, *e.Chunk})
		case as.EventModelCallFinished, as.EventToolCallFinished:
			s := &tr.Steps[calls[e.CallID]]
			s.End = &p
			s.Response = e.Response
			s.Failure = e.Failure
			if e.Result != nil {
				s.Output = e.Result.Output
				s.BusinessError = e.Result.Error
			}
		}
	}
	return tr, nil
}
