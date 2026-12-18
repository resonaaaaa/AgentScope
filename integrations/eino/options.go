package eino

import (
	"fmt"
	"math"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

func validateParameters(p as.ModelParameters) error {
	if p.Temperature != nil && (math.IsNaN(*p.Temperature) || *p.Temperature < 0 || *p.Temperature > 2) {
		return fmt.Errorf("%w: temperature outside [0,2]", ErrUnsupportedOption)
	}
	if p.TopP != nil && (math.IsNaN(*p.TopP) || *p.TopP < 0 || *p.TopP > 1) {
		return fmt.Errorf("%w: top-p outside [0,1]", ErrUnsupportedOption)
	}
	if p.MaxTokens != nil && *p.MaxTokens <= 0 {
		return fmt.Errorf("%w: max tokens must be positive", ErrUnsupportedOption)
	}
	return nil
}

// Eino exposes common options, but does not expose provider-specific setters.
// Inspect each option independently so an unobservable setter cannot be
// silently accepted alongside a supported option.
func resolveOptions(cfg Config, opts []model.Option) (string, as.ModelParameters, error) {
	var params as.ModelParameters
	if cfg.Temperature != nil {
		v := float64(float32(*cfg.Temperature))
		params.Temperature = &v
	}
	if cfg.TopP != nil {
		v := float64(float32(*cfg.TopP))
		params.TopP = &v
	}
	params.MaxTokens = clonePtr(cfg.MaxTokens)
	name := cfg.Model
	for i, opt := range opts {
		o := model.GetCommonOptions(nil, opt)
		if o.Stop != nil || o.Tools != nil || o.DeferredTools != nil || o.ToolSearchTool != nil || o.AgenticToolChoice != nil || len(o.AllowedToolNames) != 0 {
			return "", as.ModelParameters{}, fmt.Errorf("%w: option %d", ErrUnsupportedOption, i)
		}
		if o.Model == nil && o.Temperature == nil && o.TopP == nil && o.MaxTokens == nil && o.ToolChoice == nil {
			return "", as.ModelParameters{}, fmt.Errorf("%w: unrecognized option %d", ErrUnsupportedOption, i)
		}
		if o.Model != nil {
			name = *o.Model
		}
		if o.Temperature != nil {
			v := float64(*o.Temperature)
			params.Temperature = &v
		}
		if o.TopP != nil {
			v := float64(*o.TopP)
			params.TopP = &v
		}
		if o.MaxTokens != nil {
			params.MaxTokens = clonePtr(o.MaxTokens)
		}
		if o.ToolChoice != nil {
			switch *o.ToolChoice {
			case schema.ToolChoiceAllowed:
				params.ToolChoice = as.ToolChoiceAuto
			case schema.ToolChoiceForbidden:
				params.ToolChoice = as.ToolChoiceNone
			case schema.ToolChoiceForced:
				params.ToolChoice = as.ToolChoiceRequired
			default:
				return "", as.ModelParameters{}, fmt.Errorf("%w: tool choice %q", ErrUnsupportedOption, *o.ToolChoice)
			}
		}
	}
	if strings.TrimSpace(name) != name {
		return "", as.ModelParameters{}, fmt.Errorf("%w: invalid model name", ErrUnsupportedOption)
	}
	if err := validateParameters(params); err != nil {
		return "", as.ModelParameters{}, err
	}
	return name, params, nil
}

func resolveModelParameters(cfg Config, opts []model.Option) (as.ModelParameters, error) {
	_, params, err := resolveOptions(cfg, opts)
	return params, err
}

func providerOptions(req as.ModelRequest) ([]model.Option, error) {
	var opts []model.Option
	if req.Model != "" {
		opts = append(opts, model.WithModel(req.Model))
	}
	if p := req.Parameters.Temperature; p != nil {
		opts = append(opts, model.WithTemperature(float32(*p)))
	}
	if p := req.Parameters.TopP; p != nil {
		opts = append(opts, model.WithTopP(float32(*p)))
	}
	if p := req.Parameters.MaxTokens; p != nil {
		opts = append(opts, model.WithMaxTokens(*p))
	}
	switch req.Parameters.ToolChoice {
	case "":
	case as.ToolChoiceAuto:
		opts = append(opts, model.WithToolChoice(schema.ToolChoiceAllowed))
	case as.ToolChoiceNone:
		opts = append(opts, model.WithToolChoice(schema.ToolChoiceForbidden))
	case as.ToolChoiceRequired:
		opts = append(opts, model.WithToolChoice(schema.ToolChoiceForced))
	default:
		return nil, ErrUnsupportedOption
	}
	// Supply the exact tool list recorded in the request, including an empty list.
	tools := make([]*schema.ToolInfo, len(req.Tools))
	for i, definition := range req.Tools {
		info, err := ToEinoToolInfo(definition)
		if err != nil {
			return nil, err
		}
		tools[i] = info
	}
	opts = append(opts, model.WithTools(tools))
	return opts, nil
}
