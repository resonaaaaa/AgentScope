package trace

import (
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/recording"
	"math"
)

// UsageEvidence locates a model start and both possible sources of token counts.
type UsageEvidence struct {
	Start            uint64
	FinalAt, FrameAt uint64
	Final, Observed  int64
	Conflict         bool
}

type UsageSummary struct {
	Confirmed, Observed int64
	Missing             int
	Status              string
	Invalid             bool
	Calls               []UsageEvidence
}

func (t Trace) Complete() bool {
	if t.End == nil || t.Legacy != nil && t.Legacy.RecordingStatus != recording.RecordingComplete {
		return false
	}
	for _, s := range t.Steps {
		if s.End == nil {
			return false
		}
	}
	return true
}

func validUsage(u *as.Usage) bool {
	return u != nil && u.TotalTokens >= 0 && u.PromptTokens >= 0 && u.CompletionTokens >= 0
}

// Usage counts only final responses in Confirmed. An interrupted stream can
// contribute an observation, but never proves the complete cost of a call.
func (t Trace) Usage() UsageSummary {
	out := UsageSummary{Status: "unavailable"}
	for _, s := range t.Steps {
		if s.Kind != "model" {
			continue
		}
		e := UsageEvidence{Start: s.Start.Sequence}
		var frame *as.Usage
		for _, f := range s.Frames {
			if u := f.Chunk.Usage; u != nil {
				if frame != nil {
					e.Conflict = true
					continue
				}
				frame = u
				e.FrameAt = f.Sequence
				e.Observed = int64(u.TotalTokens)
			}
		}
		var final *as.Usage
		if s.Response != nil {
			final = s.Response.Usage
		}
		if validUsage(final) && s.End != nil {
			e.FinalAt = s.End.Sequence
			e.Final = int64(final.TotalTokens)
			if frame != nil && *frame != *final {
				e.Conflict = true
			}
			if e.Final > math.MaxInt64-out.Confirmed {
				out.Invalid = true
			} else {
				out.Confirmed += e.Final
			}
		} else {
			out.Missing++
			if final != nil {
				out.Invalid = true
			}
			if frame != nil {
				if !validUsage(frame) || e.Conflict || e.Observed > math.MaxInt64-out.Observed {
					out.Invalid = true
				} else {
					out.Observed += e.Observed
				}
			}
		}
		out.Calls = append(out.Calls, e)
	}
	if len(out.Calls) > out.Missing {
		out.Status = "partial"
		if out.Missing == 0 && !out.Invalid {
			out.Status = "complete"
		}
	}
	return out
}
