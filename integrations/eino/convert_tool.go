package eino

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
	as "github.com/resonaaaaa/AgentScope/agentscope"
)

func validateToolCall(call as.ToolCall) error {
	if strings.TrimSpace(call.ID) == "" || strings.TrimSpace(call.Name) == "" {
		return fmt.Errorf("%w: %w: missing ID or name", ErrConversion, ErrUnsupportedToolCall)
	}
	if err := as.ValidateToolArguments(call.Arguments); err != nil {
		return fmt.Errorf("%w: %w: %w: %w", ErrConversion, ErrUnsupportedToolCall, ErrInvalidJSON, err)
	}
	return nil
}

func ToAgentScopeToolCall(call schema.ToolCall) (as.ToolCall, error) {
	if (call.Type != "" && call.Type != "function") || len(call.Extra) != 0 {
		return as.ToolCall{}, fmt.Errorf("%w: %w: tool type or Extra", ErrConversion, ErrUnsupportedToolCall)
	}
	result := as.ToolCall{ID: call.ID, Name: call.Function.Name, Arguments: []byte(call.Function.Arguments)}
	if err := validateToolCall(result); err != nil {
		return as.ToolCall{}, err
	}
	return result, nil
}

func ToEinoToolCall(call as.ToolCall) (schema.ToolCall, error) {
	if err := validateToolCall(call); err != nil {
		return schema.ToolCall{}, err
	}
	return schema.ToolCall{ID: call.ID, Type: "function", Function: schema.FunctionCall{Name: call.Name, Arguments: string(call.Arguments)}}, nil
}

// schemaObject accepts the supported JSON Schema vocabulary recursively. Other
// keywords are rejected before round-trip conversion can discard them.
func schemaObject(value any, root bool) error {
	if _, ok := value.(bool); ok && !root {
		return nil
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return ErrUnsupportedToolSchema
	}
	for key, v := range obj {
		switch key {
		case "type":
			typ, ok := v.(string)
			if !ok || (root && typ != "object") {
				return ErrUnsupportedToolSchema
			}
			switch typ {
			case "object", "array", "string", "number", "integer", "boolean", "null":
			default:
				return ErrUnsupportedToolSchema
			}
		case "properties":
			props, ok := v.(map[string]any)
			if !ok {
				return ErrUnsupportedToolSchema
			}
			for _, child := range props {
				if err := schemaObject(child, false); err != nil {
					return err
				}
			}
		case "items", "additionalProperties":
			if err := schemaObject(v, false); err != nil {
				return err
			}
		case "required":
			items, ok := v.([]any)
			if !ok {
				return ErrUnsupportedToolSchema
			}
			seen := map[string]bool{}
			for _, item := range items {
				name, ok := item.(string)
				if !ok || seen[name] {
					return ErrUnsupportedToolSchema
				}
				seen[name] = true
			}
		case "enum":
			items, ok := v.([]any)
			if !ok || len(items) == 0 {
				return ErrUnsupportedToolSchema
			}
		case "description", "title", "format", "pattern":
			if _, ok := v.(string); !ok {
				return ErrUnsupportedToolSchema
			}
		case "$schema":
			if !root || v != jsonschema.Version {
				return ErrUnsupportedToolSchema
			}
		case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf":
			if _, ok := v.(json.Number); !ok {
				return ErrUnsupportedToolSchema
			}
		case "minLength", "maxLength", "minItems", "maxItems", "minProperties", "maxProperties":
			n, ok := v.(json.Number)
			if !ok {
				return ErrUnsupportedToolSchema
			}
			i, err := n.Int64()
			if err != nil || i < 0 {
				return ErrUnsupportedToolSchema
			}
		case "uniqueItems":
			if _, ok := v.(bool); !ok {
				return ErrUnsupportedToolSchema
			}
		case "default", "const":
			// Any JSON value is allowed.
		default:
			return fmt.Errorf("%w: keyword %q", ErrUnsupportedToolSchema, key)
		}
	}
	return nil
}

func parseSchema(raw []byte) (*jsonschema.Schema, error) {
	var source any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !json.Valid(raw) || decoder.Decode(&source) != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedToolSchema, ErrInvalidJSON)
	}
	if err := schemaObject(source, true); err != nil {
		return nil, err
	}
	// The schema library renders {} as boolean true. Tool arguments are
	// always objects, so use the same unconstrained object as nil ParamsOneOf.
	if obj, ok := source.(map[string]any); ok && len(obj) == 0 {
		source = map[string]any{"type": "object"}
		raw = []byte(`{"type":"object"}`)
	}
	var parsed jsonschema.Schema
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedToolSchema, err)
	}
	// Detect any constraint lost by the Eino schema representation.
	encoded, err := json.Marshal(&parsed)
	if err != nil {
		return nil, err
	}
	var restored any
	decoder = json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err = decoder.Decode(&restored); err != nil {
		return nil, err
	}
	// The schema library omits empty required and false uniqueItems. These
	// omissions preserve the same constraints, so compare their semantics.
	normalizeEmptyConstraints(source)
	normalizeEmptyConstraints(restored)
	if !reflect.DeepEqual(source, restored) {
		return nil, fmt.Errorf("%w: schema does not round-trip", ErrUnsupportedToolSchema)
	}
	return &parsed, nil
}

func normalizeEmptyConstraints(value any) {
	obj, ok := value.(map[string]any)
	if !ok {
		return
	}
	if required, ok := obj["required"].([]any); ok && len(required) == 0 {
		delete(obj, "required")
	}
	if obj["uniqueItems"] == false {
		delete(obj, "uniqueItems")
	}
	if properties, ok := obj["properties"].(map[string]any); ok {
		for _, property := range properties {
			normalizeEmptyConstraints(property)
		}
	}
	for _, key := range []string{"items", "additionalProperties"} {
		normalizeEmptyConstraints(obj[key])
	}
}

// Eino's ParamsOneOf converter may panic on nil nested ParameterInfo values.
// Keep malformed user-supplied tool schemas inside the conversion error boundary.
func encodeToolSchema(info *schema.ToolInfo) (raw []byte, err error) {
	defer func() {
		if recover() != nil {
			raw = nil
			err = ErrUnsupportedToolSchema
		}
	}()
	sc, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		return nil, err
	}
	if sc == nil {
		return []byte(`{"type":"object"}`), nil
	}
	return json.Marshal(sc)
}

func ToAgentScopeToolDefinition(info *schema.ToolInfo) (as.ToolDefinition, error) {
	if info == nil || strings.TrimSpace(info.Name) == "" || strings.TrimSpace(info.Name) != info.Name || len(info.Extra) != 0 {
		return as.ToolDefinition{}, fmt.Errorf("%w: %w: invalid tool info", ErrConversion, ErrUnsupportedToolSchema)
	}
	raw, err := encodeToolSchema(info)
	if err == nil {
		_, err = parseSchema(raw)
	}
	if err != nil {
		return as.ToolDefinition{}, fmt.Errorf("%w: tool %q: %w: %w", ErrConversion, info.Name, ErrUnsupportedToolSchema, err)
	}
	return as.ToolDefinition{Name: info.Name, Description: info.Desc, Parameters: raw}, nil
}

func ToEinoToolInfo(definition as.ToolDefinition) (*schema.ToolInfo, error) {
	if strings.TrimSpace(definition.Name) == "" || strings.TrimSpace(definition.Name) != definition.Name {
		return nil, fmt.Errorf("%w: %w: invalid tool name", ErrConversion, ErrUnsupportedToolSchema)
	}
	sc, err := parseSchema(definition.Parameters)
	if err != nil {
		return nil, fmt.Errorf("%w: tool %q: %w", ErrConversion, definition.Name, err)
	}
	return &schema.ToolInfo{Name: definition.Name, Desc: definition.Description, ParamsOneOf: schema.NewParamsOneOfByJSONSchema(sc)}, nil
}

func ToAgentScopeToolDefinitions(tools []*schema.ToolInfo) ([]as.ToolDefinition, error) {
	if tools == nil {
		return nil, nil
	}
	result := make([]as.ToolDefinition, len(tools))
	seen := map[string]bool{}
	for i, info := range tools {
		def, err := ToAgentScopeToolDefinition(info)
		if err != nil {
			return nil, fmt.Errorf("tool %d: %w", i, err)
		}
		if seen[def.Name] {
			return nil, fmt.Errorf("%w: %w: duplicate name %s", ErrConversion, ErrUnsupportedToolSchema, def.Name)
		}
		seen[def.Name] = true
		result[i] = def
	}
	return result, nil
}
