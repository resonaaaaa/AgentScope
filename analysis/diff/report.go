package diff

import (
	"encoding/json"
	"errors"
	"fmt"
	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/trace"
	"reflect"
	"sort"
	"strings"
)

var ErrInvalidTrace = errors.New("invalid trace")
var ErrTooLarge = errors.New("too many steps")

type Divergence struct {
	Left, Right uint64
	Path        string
}
type DiffReport struct {
	Pairs      []Pair
	Changes    []Divergence
	Incomplete bool
}

func (d DiffReport) ChangeCount() int { return len(d.Changes) }
func (d DiffReport) FirstDivergence() *Divergence {
	if len(d.Changes) == 0 {
		return nil
	}
	v := d.Changes[0]
	return &v
}

func equalJSON(a, b []byte) bool {
	x, ok := jsonvalue.Parse(a, true)
	y, valid := jsonvalue.Parse(b, true)
	return ok && valid && jsonvalue.Equal(jsonvalue.NormalizeNumbers(x), jsonvalue.NormalizeNumbers(y))
}
func equal(a, b any) bool {
	x, err := json.Marshal(a)
	y, other := json.Marshal(b)
	return err == nil && other == nil && equalJSON(x, y)
}
func changes(a, b trace.Step) []string {
	var out []string
	check := func(path string, x, y any) {
		if !equal(x, y) {
			out = append(out, path)
		}
	}
	check("name", a.Name, b.Name)
	check("stream", a.Stream, b.Stream)
	if a.Request != nil && b.Request != nil {
		check("request.model", a.Request.Model, b.Request.Model)
		check("request.parameters", a.Request.Parameters, b.Request.Parameters)
		check("request.tools", a.Request.Tools, b.Request.Tools)
	} else if a.Request != b.Request {
		out = append(out, "request")
	}
	check("tool.arguments", a.Arguments, b.Arguments)
	if a.End == nil || b.End == nil {
		out = append(out, "missing_end")
	}
	if a.Response != nil && b.Response != nil {
		check("response.message.content", a.Response.Message.Content, b.Response.Message.Content)
		check("response.message.role", a.Response.Message.Role, b.Response.Message.Role)
		check("response.message.tool_calls", a.Response.Message.ToolCalls, b.Response.Message.ToolCalls)
		check("response.message.tool_call_id", a.Response.Message.ToolCallID, b.Response.Message.ToolCallID)
		check("response.finish_reason", a.Response.FinishReason, b.Response.FinishReason)
		check("response.usage", a.Response.Usage, b.Response.Usage)
	} else if a.Response != b.Response {
		out = append(out, "response")
	}
	check("tool.output", a.Output, b.Output)
	check("failure", a.Failure, b.Failure)
	check("business_error", a.BusinessError, b.BusinessError)
	check("declaration_position", a.DeclarationIndex, b.DeclarationIndex)
	if len(a.Frames) != len(b.Frames) {
		out = append(out, "frames")
	} else {
		for i, f := range a.Frames {
			if !reflect.DeepEqual(f.Chunk, b.Frames[i].Chunk) {
				out = append(out, fmt.Sprintf("frames[%d]", i))
				break
			}
		}
	}
	return out
}

// Compare reports paths and event positions only. Repeated history in later
// model requests is suppressed only while each side preserves its own prefix.
func Compare(a, b trace.Trace) (DiffReport, error) {
	var d DiffReport
	for _, t := range []trace.Trace{a, b} {
		if t.Version != trace.Version || t.Start.Sequence != 1 || t.Options == nil {
			return d, ErrInvalidTrace
		}
		if len(t.Steps) > 10000 {
			return d, ErrTooLarge
		}
	}
	add := func(l, r uint64, p string) { d.Changes = append(d.Changes, Divergence{l, r, p}) }
	if !equal(a.Options.Input, b.Options.Input) {
		add(1, 1, "run.input")
	}
	if a.Options.AgentType != b.Options.AgentType || a.Options.AgentVersion != b.Options.AgentVersion || !equal(a.Options.Config, b.Options.Config) {
		add(1, 1, "run.config")
	}
	d.Incomplete = !a.Complete() || !b.Complete()
	d.Pairs = Align(a, b)
	bySeq := func(t trace.Trace) map[uint64]trace.Step {
		m := map[uint64]trace.Step{}
		for _, s := range t.Steps {
			m[s.Start.Sequence] = s
		}
		return m
	}
	left, right := bySeq(a), bySeq(b)
	var prevA, prevB []as.Message
	for i := range d.Pairs {
		p := &d.Pairs[i]
		if p.Match != "stable" {
			add(p.Left, p.Right, p.Match)
			continue
		}
		x, y := left[p.Left], right[p.Right]
		if p.Reordered {
			add(p.Left, p.Right, "start_order")
		}
		if x.Request != nil && y.Request != nil {
			u, v := x.Request.Messages, y.Request.Messages
			skip := 0
			if len(prevA) == len(prevB) && len(u) >= len(prevA) && len(v) >= len(prevB) && equal(u[:len(prevA)], prevA) && equal(v[:len(prevB)], prevB) {
				skip = len(prevA)
			}
			for j := skip; j < max(len(u), len(v)); j++ {
				if j >= len(u) || j >= len(v) || !equal(u[j], v[j]) {
					p.Changes = append(p.Changes, fmt.Sprintf("request.messages[%d]", j))
				}
			}
			prevA, prevB = u, v
		}
		for _, path := range p.Changes {
			l, r := p.Left, p.Right
			if (strings.HasPrefix(path, "response") || path == "failure" || path == "tool.output" || path == "business_error") && x.End != nil && y.End != nil {
				l, r = x.End.Sequence, y.End.Sequence
			}
			add(l, r, path)
		}
	}
	if a.End == nil || b.End == nil {
		add(0, 0, "missing_run_end")
	} else if a.Outcome != nil && b.Outcome != nil {
		for _, c := range []struct {
			p    string
			x, y any
		}{{"run.status", a.Outcome.Status, b.Outcome.Status}, {"run.error", a.Outcome.Error, b.Outcome.Error}, {"run.output", a.Outcome.Output, b.Outcome.Output}} {
			if !equal(c.x, c.y) {
				add(a.End.Sequence, b.End.Sequence, c.p)
			}
		}
	}
	pos := func(c Divergence) uint64 {
		if c.Left == 0 {
			return c.Right
		}
		return c.Left
	}
	sort.SliceStable(d.Changes, func(i, j int) bool { x, y := pos(d.Changes[i]), pos(d.Changes[j]); return x != 0 && (y == 0 || x < y) })
	return d, nil
}
