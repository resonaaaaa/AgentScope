package evaluate

import (
	"encoding/json"
	"errors"
	"fmt"
	as "github.com/resonaaaaa/AgentScope/agentscope"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/internal/protection"
	"github.com/resonaaaaa/AgentScope/trace"
)

var ErrInvalidTrace = errors.New("invalid evaluation trace")

type facts struct {
	trace       trace.Trace
	complete    bool
	tools       map[string][]int
	models      []int
	toolInputs  map[int]any
	output      any
	validOutput bool
	content     string
	missing     []Location
	credentials []string
}

func prepare(t trace.Trace, credentials []string) (*facts, error) {
	if t.RunID == "" || t.Version != trace.Version || t.Start.Sequence != 1 || (t.End == nil) != (t.Outcome == nil) {
		return nil, ErrInvalidTrace
	}
	f := &facts{trace: t, complete: t.Complete(),
		tools: make(map[string][]int), toolInputs: make(map[int]any), credentials: credentials}
	if t.Outcome != nil && t.Outcome.Output != nil {
		o := t.Outcome.Output
		switch o.Type {
		case "json":
			f.content = string(o.Data)
		case "message":
			var m as.Message
			if json.Unmarshal(o.Data, &m) != nil {
				return nil, ErrInvalidTrace
			}
			f.content = m.Content
		case "text":
			if json.Unmarshal(o.Data, &f.content) != nil {
				return nil, ErrInvalidTrace
			}
		default:
			return nil, ErrInvalidTrace
		}
		v, ok := jsonvalue.Parse([]byte(f.content), false)
		f.output, f.validOutput = jsonvalue.NormalizeNumbers(v), ok
	}
	for i, s := range t.Steps {
		if s.Kind == "tool" {
			f.tools[s.Name] = append(f.tools[s.Name], i)
			v, ok := jsonvalue.Parse(s.Arguments, false)
			if !ok {
				return nil, fmt.Errorf("%w: step %d has ambiguous tool input", ErrInvalidTrace, i)
			}
			f.toolInputs[i] = jsonvalue.NormalizeNumbers(v)
			continue
		}
		if s.Kind != "model" {
			return nil, ErrInvalidTrace
		}
		f.models = append(f.models, i)
		if s.Response == nil || s.Response.Usage == nil {
			f.missing = append(f.missing, f.stepLocation(i, "model_output.usage"))
			continue
		}
	}
	return f, nil
}
func (f *facts) display(s string) string {
	return protection.DisplayText(s, f.credentials...)
}

func (f *facts) stepLocation(index int, path string) Location {
	step := f.trace.Steps[index]
	return Location{Path: f.display(path), StepIndex: &index, StartedSequence: step.Start.Sequence, CallID: f.display(step.CallID)}
}
