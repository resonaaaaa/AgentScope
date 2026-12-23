package agentscope

import (
	"bytes"
	"errors"
	"fmt"
)

var ErrInsufficientEvidence = errors.New("insufficient recording evidence")

// Divergence identifies the first mismatched historical event without exposing values.
type Divergence struct {
	Sequence uint64
	Path     string
}

func (d *Divergence) Error() string {
	return fmt.Sprintf("replay mismatch at event %d (%s)", d.Sequence, d.Path)
}
func (d *Divergence) Unwrap() error { return ErrReplayMismatch }
func sameEvidence(x, y any) bool    { return bytes.Equal(encoded("", x).Payload, encoded("", y).Payload) }
func (s *replaySession) checkStart(o RunOptions) error {
	a := s.options
	if s.outcome != nil && s.outcome.Error != nil && s.outcome.Error.Kind == "" {
		return ErrInsufficientEvidence
	}
	if a.Input == nil || a.AgentType == "" || a.AgentVersion == "" || a.Config == nil || s.outcome == nil || s.outcome.Status == RunStatusSucceeded && s.outcome.Output == nil {
		return ErrInsufficientEvidence
	}
	for _, c := range s.order {
		if c.end == nil {
			return ErrInsufficientEvidence
		}
	}
	switch {
	case a.AgentType != o.AgentType:
		return &Divergence{1, "agent.type"}
	case a.AgentVersion != o.AgentVersion:
		return &Divergence{1, "agent.version"}
	case !sameEvidence(a.Input, o.Input):
		return &Divergence{1, "input"}
	case !sameEvidence(a.Config, o.Config):
		return &Divergence{1, "config"}
	}
	return nil
}

// Called with the lifecycle lock held. A rejected start never consumes its slot.
func (r *Run) diverge(path string) error {
	s := r.history
	seq := s.last
	if i := len(r.used); i < len(s.order) {
		seq = s.order[i].seq
	}
	return r.noteMismatch(seq, path)
}
func (r *Run) noteMismatch(seq uint64, path string) error {
	d := Divergence{seq, path}
	if r.first == nil {
		copy := d
		r.first = &copy
	}
	return &d
}
func (r *Run) FirstDivergence() *Divergence {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.first == nil {
		return nil
	}
	v := *r.first
	return &v
}
func (r *Run) checkFinish(o RunOutcome) error {
	s := r.history
	switch {
	case r.first != nil:
		return &Divergence{r.first.Sequence, r.first.Path}
	case len(r.used) != len(s.order):
		return r.diverge("call.missing")
	case o.Status != s.outcome.Status:
		return r.diverge("status")
	case !sameEvidence(o.Error, s.outcome.Error):
		return r.diverge("error")
	case !sameEvidence(o.Output, s.outcome.Output):
		return r.diverge("output")
	}
	return nil
}

// Report only schema paths. Never include request values or caller-supplied keys.
func mismatchPath(h *historicalCall, got callStart) string {
	if h == nil {
		return "call.identity"
	}
	want := h.start
	if want.Request == nil {
		if want.Name != got.Name {
			return "tool.name"
		}
		return "tool.arguments"
	}
	a, b := want.Request, got.Request
	switch {
	case want.Stream != got.Stream:
		return "request.stream"
	case a.Model != b.Model:
		return "request.model"
	case !sameEvidence(a.Parameters, b.Parameters):
		return "request.parameters"
	case !sameEvidence(a.Tools, b.Tools):
		return "request.tools"
	}
	for i, m := range a.Messages {
		if i >= len(b.Messages) || !sameEvidence(m, b.Messages[i]) {
			return fmt.Sprintf("request.messages[%d]", i)
		}
	}
	return "request.messages"
}
