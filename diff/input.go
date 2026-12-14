package diff

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/inspect"
	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
	"github.com/resonaaaaa/AgentScope/snapshotfile"
)

var (
	ErrInvalidTrace     = errors.New("invalid diff trace")
	ErrDiagnosticExport = errors.New("Diagnostic Export cannot be compared precisely; use a Replay Snapshot")
)

func validateInput(input Input) error {
	switch input.Format {
	case "", snapshotfile.ReplaySnapshot:
	case snapshotfile.DiagnosticExport:
		return ErrDiagnosticExport
	default:
		return fmt.Errorf("%w: unsupported source format", ErrInvalidTrace)
	}
	if len(input.Trace.Steps) > maxSteps {
		return ErrTooLarge
	}
	if err := input.Trace.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidTrace, err)
	}
	return nil
}

type value struct {
	data    any
	summary string
}

func (v value) label() string {
	if v.summary == "" {
		return "unset"
	}
	return v.summary
}

func (v value) equal(other value) bool {
	return v.summary == other.summary && jsonvalue.Equal(v.data, other.data)
}

func text(v string) value { return value{v, fmt.Sprintf("string (%d bytes)", len(v))} }
func count(n int) value   { return value{n, fmt.Sprintf("%d items", n)} }

func number[T int | float64](v *T) value {
	if v == nil {
		return value{}
	}
	return value{*v, "number"}
}

func businessJSON(data json.RawMessage) (value, error) {
	if data == nil {
		return value{}, nil
	}
	parsed, ok := jsonvalue.Parse(data, false)
	if !ok {
		return value{}, errors.New("invalid JSON")
	}
	return value{jsonvalue.NormalizeNumbers(parsed), jsonvalue.Summary(parsed)}, nil
}

type message struct {
	key    string
	fields map[string]value
}

func prepareMessage(m agentscope.Message) (message, error) {
	switch m.Role {
	case agentscope.RoleSystem, agentscope.RoleUser, agentscope.RoleAssistant, agentscope.RoleTool:
	default:
		return message{}, errors.New("invalid message role")
	}
	fields := map[string]value{
		"role": text(string(m.Role)), "content": text(m.Content), "tool_calls.length": count(len(m.ToolCalls)),
	}
	var key strings.Builder
	// Quote each string so different role, content, and call boundaries remain distinct.
	fmt.Fprintf(&key, "%q%q", m.Role, m.Content)
	for i, call := range m.ToolCalls {
		path := fmt.Sprintf("tool_calls[%d]", i)
		arguments, err := businessJSON(call.Arguments)
		if err != nil {
			return message{}, fmt.Errorf("%s.arguments: %w", path, err)
		}
		fields[path+".name"], fields[path+".arguments"] = text(call.Name), arguments
		// The canonical JSON distinguishes values; the presence marker distinguishes absent and null.
		encoded, err := json.Marshal(arguments.data)
		if err != nil {
			return message{}, fmt.Errorf("%s.arguments: cannot encode value", path)
		}
		fmt.Fprintf(&key, "%q%t%q", call.Name, arguments.summary != "", encoded)
	}
	return message{key.String(), fields}, nil
}

type request struct {
	settings   map[string]value
	messages   []message
	before     *request
	appendFrom int
}

func prepareRequest(m *agentscope.ModelRequest, before *request) (*request, error) {
	p := m.Parameters
	switch p.ToolChoice {
	case "", agentscope.ToolChoiceNone, agentscope.ToolChoiceAuto, agentscope.ToolChoiceRequired:
	default:
		return nil, errors.New("invalid tool choice")
	}
	for _, v := range []*float64{p.Temperature, p.TopP} {
		if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
			return nil, errors.New("invalid model parameter")
		}
	}
	settings := map[string]value{
		"model": text(m.Model), "parameters.temperature": number(p.Temperature), "parameters.top_p": number(p.TopP),
		"parameters.max_tokens": number(p.MaxTokens), "parameters.tool_choice": text(string(p.ToolChoice)),
		"tools.length": count(len(m.Tools)),
	}
	for i, tool := range m.Tools {
		path := fmt.Sprintf("tools[%d]", i)
		schema, err := businessJSON(tool.Parameters)
		if err != nil {
			return nil, fmt.Errorf("%s.parameters: %w", path, err)
		}
		settings[path+".name"], settings[path+".description"], settings[path+".parameters"] = text(tool.Name), text(tool.Description), schema
	}
	messages := make([]message, len(m.Messages))
	for i, m := range m.Messages {
		var err error
		messages[i], err = prepareMessage(m)
		if err != nil {
			return nil, fmt.Errorf("messages[%d]: %w", i, err)
		}
	}
	r := &request{settings: settings, messages: messages, before: before}
	if before != nil {
		r.appendFrom = -1
		if len(messages) >= len(before.messages) {
			r.appendFrom = len(before.messages)
			for i, m := range before.messages {
				if m.key != messages[i].key {
					r.appendFrom = -1
					break
				}
			}
		}
	}
	return r, nil
}

type preparedStep struct {
	request       *request
	response      map[string]value
	input, output value
}

type preparedTrace struct {
	steps  []preparedStep
	first  *request
	config value
	output *message
}

func prepareTrace(t inspect.Trace) (preparedTrace, error) {
	p := preparedTrace{steps: make([]preparedStep, len(t.Steps))}
	var err error
	p.config, err = businessJSON(t.Run.Config)
	if err != nil {
		return preparedTrace{}, fmt.Errorf("run.config: %w", err)
	}
	if t.Run.Output != nil {
		output, err := prepareMessage(*t.Run.Output)
		if err != nil {
			return preparedTrace{}, fmt.Errorf("run.output: %w", err)
		}
		p.output = &output
	}
	var previous *request
	for i, s := range t.Steps {
		step, err := prepareStep(s, previous)
		if err != nil {
			return preparedTrace{}, fmt.Errorf("step %d: %w", i, err)
		}
		p.steps[i] = step
		if step.request != nil {
			previous = step.request
			if p.first == nil {
				p.first = previous
			}
		}
	}
	return p, nil
}

func prepareStep(s inspect.Step, previous *request) (preparedStep, error) {
	var p preparedStep
	if s.Kind == inspect.ToolStep {
		var err error
		p.input, err = businessJSON(s.ToolInput)
		if err != nil {
			return p, fmt.Errorf("tool_input: %w", err)
		}
		p.output, err = businessJSON(s.ToolOutput)
		if err != nil {
			return p, fmt.Errorf("tool_output: %w", err)
		}
		return p, nil
	}
	var err error
	p.request, err = prepareRequest(s.ModelInput, previous)
	if err != nil || s.ModelOutput == nil {
		return p, err
	}
	m := s.ModelOutput
	switch m.FinishReason {
	case agentscope.FinishReasonStop, agentscope.FinishReasonToolCall, agentscope.FinishReasonLength:
	default:
		return p, errors.New("invalid finish reason")
	}
	output, err := prepareMessage(m.Message)
	if err != nil {
		return p, fmt.Errorf("model_output.message: %w", err)
	}
	p.response = map[string]value{"finish_reason": text(string(m.FinishReason))}
	for path, v := range output.fields {
		p.response["message."+path] = v
	}
	return p, nil
}
