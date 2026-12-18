// Package diff compares trace evidence without consuming replay identities.
package diff

import (
	"bytes"
	"reflect"

	as "github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/trace"
)

// Pair refers to start sequences. Only stable matches can establish equality.
type Pair struct {
	Left, Right uint64
	Match       string
	Reordered   bool
	Changes     []string
}

type identity struct{ kind, key, decl string }
type index struct {
	models   map[string]trace.Step
	byID     map[identity]int
	byParent map[string]map[int]int
}

func (x index) key(s trace.Step) identity {
	if s.Kind == "model" {
		return identity{"model", string(s.ModelKey), ""}
	}
	if s.Origin == as.ToolCallOriginDirect {
		return identity{"direct", string(s.ToolKey), ""}
	}
	return identity{"declared", string(x.models[s.SourceModelCallID].ModelKey), s.ToolCallID}
}

func build(t trace.Trace) index {
	x := index{map[string]trace.Step{}, map[identity]int{}, map[string]map[int]int{}}
	for i, s := range t.Steps {
		if s.Kind == "model" {
			x.models[s.CallID] = s
		}
		k := x.key(s)
		x.byID[k] = i
		if s.DeclarationIndex != nil {
			if x.byParent[k.key] == nil {
				x.byParent[k.key] = map[int]int{}
			}
			x.byParent[k.key][*s.DeclarationIndex] = i
		}
	}
	return x
}

func unique(parent, child trace.Step) bool {
	n := 0
	if parent.Response != nil {
		for _, d := range parent.Response.Message.ToolCalls {
			if d.Name == child.Name && bytes.Equal(d.Arguments, child.Arguments) {
				n++
			}
		}
	}
	return n == 1
}

// Align uses stable identities scoped by model. Positional candidates are
// informational only. A cross-version comparison has no common call identity.
func Align(a, b trace.Trace) []Pair {
	x, y := build(a), build(b)
	used := make([]bool, len(b.Steps))
	pairs := make([]Pair, 0, len(a.Steps)+len(b.Steps))
	for i, s := range a.Steps {
		p := Pair{Left: s.Start.Sequence, Match: "left_only"}
		k := x.key(s)
		if a.Version != 2 || b.Version != 2 || k.key == "" {
			p.Match = "unknown"
		} else if j, ok := y.byID[k]; ok {
			other := b.Steps[j]
			p.Right = other.Start.Sequence
			p.Match = "stable"
			used[j] = true
			p.Reordered = i != j
			p.Changes = changes(s, other)
		} else if s.DeclarationIndex != nil {
			if j, ok := y.byParent[k.key][*s.DeclarationIndex]; ok {
				o := b.Steps[j]
				_, stable := x.byID[y.key(o)]
				if !stable && o.Name == s.Name && bytes.Equal(o.Arguments, s.Arguments) {
					p.Match = "ambiguous"
					if unique(x.models[s.SourceModelCallID], s) && unique(y.models[o.SourceModelCallID], o) {
						p.Match = "candidate"
						p.Right = o.Start.Sequence
						used[j] = true
					}
				}
			}
		}
		pairs = append(pairs, p)
	}
	for j, s := range b.Steps {
		if !used[j] {
			match := "right_only"
			if a.Version != 2 || b.Version != 2 {
				match = "unknown"
			}
			pairs = append(pairs, Pair{Right: s.Start.Sequence, Match: match})
		}
	}
	return pairs
}

func changes(a, b trace.Step) []string {
	var out []string
	if a.Name != b.Name || a.Stream != b.Stream || !reflect.DeepEqual(a.Request, b.Request) || !bytes.Equal(a.Arguments, b.Arguments) {
		out = append(out, "input")
	}
	if (a.End == nil) != (b.End == nil) || !reflect.DeepEqual(a.Response, b.Response) || !bytes.Equal(a.Output, b.Output) {
		out = append(out, "result")
	}
	if !reflect.DeepEqual(a.Failure, b.Failure) || !reflect.DeepEqual(a.BusinessError, b.BusinessError) {
		out = append(out, "error")
	}
	if !reflect.DeepEqual(a.DeclarationIndex, b.DeclarationIndex) {
		out = append(out, "declaration_position")
	}
	if len(a.Frames) != len(b.Frames) {
		return append(out, "frames")
	}
	for i, f := range a.Frames {
		if !reflect.DeepEqual(f.Chunk, b.Frames[i].Chunk) {
			return append(out, "frames")
		}
	}
	return out
}
