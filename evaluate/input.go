package evaluate

import (
	"errors"
	"fmt"
	"math"

	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/internal/protection"
	"github.com/resonaaaaa/AgentScope/recording"
)

var ErrInvalidTrace = errors.New("invalid evaluation trace")

type facts struct {
	trace       inspect.Trace
	complete    bool
	tools       map[string][]int
	models      []int
	toolInputs  map[int]any
	output      any
	validOutput bool
	summary     inspect.TraceSummary
	missing     []Location
	credentials []string
}

func prepare(t inspect.Trace, set RuleSet, credentials []string) (*facts, error) {
	if err := t.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTrace, err)
	}
	f := &facts{trace: t, complete: t.Run.RecordingStatus == recording.RecordingComplete,
		tools: make(map[string][]int), toolInputs: make(map[int]any), credentials: credentials}
	for _, rule := range set.rules {
		if rule.kind == OutputJSON && t.Run.Output != nil {
			v, ok := jsonvalue.Parse([]byte(t.Run.Output.Content), false)
			f.output, f.validOutput = jsonvalue.NormalizeNumbers(v), ok
			break
		}
	}
	var prompt, completion, total int64
	for i, s := range t.Steps {
		if s.Kind == inspect.ToolStep {
			f.tools[s.ToolName] = append(f.tools[s.ToolName], i)
			v, ok := jsonvalue.Parse(s.ToolInput, false)
			if !ok {
				return nil, fmt.Errorf("%w: step %d has ambiguous tool input", ErrInvalidTrace, i)
			}
			f.toolInputs[i] = jsonvalue.NormalizeNumbers(v)
			continue
		}
		f.models = append(f.models, i)
		if s.ModelOutput == nil || s.ModelOutput.Usage == nil {
			f.missing = append(f.missing, f.stepLocation(i, "model_output.usage"))
			continue
		}
		usage := s.ModelOutput.Usage
		if !addUsage(&prompt, usage.PromptTokens) || !addUsage(&completion, usage.CompletionTokens) || !addUsage(&total, usage.TotalTokens) {
			return nil, fmt.Errorf("%w: negative or overflowing token usage at step %d", ErrInvalidTrace, i)
		}
	}
	f.summary = t.Summary()
	return f, nil
}

func addUsage(sum *int64, amount int) bool {
	if amount < 0 || int64(amount) > math.MaxInt64-*sum {
		return false
	}
	*sum += int64(amount)
	return true
}

func (f *facts) display(s string) string {
	return protection.DisplayText(s, f.credentials...)
}

func (f *facts) stepLocation(index int, path string) Location {
	step := f.trace.Steps[index]
	return Location{Path: f.display(path), StepIndex: &index, StartedSequence: step.StartedSequence, CallID: f.display(step.CallID)}
}
