// Package inspect builds protected summaries for historical traces.
package inspect

import (
	"strings"

	"github.com/resonaaaaa/AgentScope/internal/protection"
	"github.com/resonaaaaa/AgentScope/trace"
)

// Timeline omits payloads, identifiers, parameters and free-form errors. All
// relationships refer to sequence numbers within this source.
type Timeline struct {
	Version                                                    int
	ModelCalls, ToolCalls, Pending, Failures, BusinessFailures int
	Status                                                     string
	Complete                                                   bool
	MissingRunEnd                                              bool
	Steps                                                      []Call
	Usage                                                      trace.UsageSummary
}

type Call struct {
	Kind, Status       string
	Start, End, Source uint64
	DeclarationIndex   *int
	Declarations       int
	Frames             []uint64
	Prefix             string
	Stage              string
}

func Describe(t trace.Trace, credentials ...string) Timeline {
	out := Timeline{Version: t.Version, Complete: t.Complete(), MissingRunEnd: t.End == nil, Usage: t.Usage(), Status: "unknown"}
	if t.Outcome != nil {
		out.Status = string(t.Outcome.Status)
	}
	starts := map[string]uint64{}
	for _, s := range t.Steps {
		if s.Kind == "model" {
			out.ModelCalls++
		} else {
			out.ToolCalls++
		}
		if s.End == nil {
			out.Pending++
		}
		if s.Failure != nil {
			out.Failures++
		}
		if s.BusinessError != nil {
			out.BusinessFailures++
		}
		starts[s.CallID] = s.Start.Sequence
		c := Call{Kind: s.Kind, Start: s.Start.Sequence, Status: "pending", Source: starts[s.SourceModelCallID]}
		if s.DeclarationIndex != nil {
			i := *s.DeclarationIndex
			c.DeclarationIndex = &i
		}
		if s.End != nil {
			c.End = s.End.Sequence
			c.Status = "succeeded"
		}
		if s.Response != nil {
			c.Declarations = len(s.Response.Message.ToolCalls)
		}
		if s.BusinessError != nil {
			c.Status = "business_error"
		}
		if s.Failure != nil {
			c.Status = "failed"
			c.Stage = string(s.Failure.Stage)
		}
		var text strings.Builder
		for _, f := range s.Frames {
			c.Frames = append(c.Frames, f.Sequence)
			if s.Response == nil {
				text.WriteString(f.Chunk.Delta.Content)
			}
		}
		// Join before scanning to catch credentials split across transport frames.
		c.Prefix = protection.DisplayText(text.String(), credentials...)
		out.Steps = append(out.Steps, c)
	}
	return out
}
