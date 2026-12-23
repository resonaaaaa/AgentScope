// Test coverage:
// - Product and inventory queries, plus tool definitions and schemas.
// - Invalid products, IDs, names, JSON, unknown fields, and canceled contexts.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/resonaaaaa/AgentScope/agentscope"
	"github.com/resonaaaaa/AgentScope/internal/demotools"
)

func mustDemoRegistry(t *testing.T) *agentscope.ToolRegistry {
	t.Helper()
	registry := &agentscope.ToolRegistry{}
	for _, tool := range demotools.ProductTools() {
		if err := registry.Register(tool.Definition, tool.Executor); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

func assertJSONEqual(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var gotValue, wantValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("invalid result JSON %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatalf("invalid expected JSON %q: %v", want, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Errorf("result = %s; want %s", got, want)
	}
}

func TestDemoToolsQueryProducts(t *testing.T) {
	registry := mustDemoRegistry(t)
	tests := []struct {
		name      string
		tool      string
		productID string
		want      string
	}{
		{"P1001 information", "get_product_info", "P1001", `{"product_id":"P1001","name":"Mechanical Keyboard","price":"79.99","currency":"USD"}`},
		{"P1002 information", "get_product_info", "P1002", `{"product_id":"P1002","name":"Wireless Mouse","price":"29.99","currency":"USD"}`},
		{"P1001 inventory", "get_inventory", "P1001", `{"product_id":"P1001","available_quantity":42}`},
		{"P1002 inventory", "get_inventory", "P1002", `{"product_id":"P1002","available_quantity":15}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arguments, err := json.Marshal(struct {
				ProductID string `json:"product_id"`
			}{ProductID: tt.productID})
			if err != nil {
				t.Fatalf("marshal arguments: %v", err)
			}
			result, err := registry.Execute(context.Background(), agentscope.ToolCallRequest{Name: tt.tool, Arguments: arguments})
			if err != nil {
				t.Fatalf("Execute(%q): %v", tt.tool, err)
			}
			assertJSONEqual(t, result.Output, tt.want)
		})
	}
}

func TestDemoToolDefinitions(t *testing.T) {
	definitions := mustDemoRegistry(t).Definitions()
	if len(definitions) != 2 {
		t.Fatalf("definition count = %d; want 2", len(definitions))
	}
	if definitions[1].Name != "get_inventory" || definitions[0].Name != "get_product_info" {
		t.Errorf("definition order = %q, %q", definitions[0].Name, definitions[1].Name)
	}
	for _, definition := range definitions {
		if definition.Description == "" {
			t.Errorf("%q has no description", definition.Name)
		}
		var schema struct {
			Type                 string                     `json:"type"`
			Properties           map[string]json.RawMessage `json:"properties"`
			Required             []string                   `json:"required"`
			AdditionalProperties *bool                      `json:"additionalProperties"`
		}
		if err := json.Unmarshal(definition.Parameters, &schema); err != nil {
			t.Fatalf("%q schema: %v", definition.Name, err)
		}
		if schema.Type != "object" || len(schema.Properties) != 1 ||
			!reflect.DeepEqual(schema.Required, []string{"product_id"}) ||
			schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Errorf("%q schema = %+v", definition.Name, schema)
		}
		var productID struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(schema.Properties["product_id"], &productID); err != nil || productID.Type != "string" {
			t.Errorf("%q product_id schema = %+v, %v", definition.Name, productID, err)
		}
	}
}

func TestDemoToolsRejectInvalidArguments(t *testing.T) {
	registry := mustDemoRegistry(t)
	tests := []struct {
		name      string
		arguments string
		wantError string
	}{
		{"unknown product", `{"product_id":"P9999"}`, "not found"},
		{"missing ID", `{}`, "invalid product_id"},
		{"empty ID", `{"product_id":""}`, "invalid product_id"},
		{"whitespace ID", `{"product_id":"   "}`, "invalid product_id"},
		{"leading space in ID", `{"product_id":" P1001"}`, "invalid product_id"},
		{"trailing space in ID", `{"product_id":"P1001 "}`, "invalid product_id"},
		{"malformed JSON", `{"product_id":`, agentscope.ErrInvalidToolCall.Error()},
		{"unknown field", `{"product_id":"P1001","extra":true}`, "unknown field"},
		{"wrong ID type", `{"product_id":1001}`, "cannot unmarshal"},
		{"JSON array", `["P1001"]`, agentscope.ErrInvalidToolCall.Error()},
		{"JSON null", `null`, agentscope.ErrInvalidToolCall.Error()},
		{"trailing JSON", `{"product_id":"P1001"}{}`, agentscope.ErrInvalidToolCall.Error()},
	}
	for _, tool := range []string{"get_product_info", "get_inventory"} {
		for _, tt := range tests {
			t.Run(tool+"/"+tt.name, func(t *testing.T) {
				result, err := registry.Execute(context.Background(), agentscope.ToolCallRequest{Name: tool, Arguments: json.RawMessage(tt.arguments)})
				if err == nil || result.Output != nil {
					t.Fatalf("Execute(%q, %s) = %v, %v; want error", tool, tt.arguments, result, err)
				}
				if !strings.Contains(err.Error(), tt.wantError) {
					t.Errorf("error = %v; want %q", err, tt.wantError)
				}
			})
		}
	}
}

func TestDemoToolsRejectInvalidToolName(t *testing.T) {
	registry := mustDemoRegistry(t)
	for _, name := range []string{"", " ", " get_product_info", "get_product_info ", "unknown"} {
		t.Run(name, func(t *testing.T) {
			_, err := registry.Execute(context.Background(), agentscope.ToolCallRequest{Name: name, Arguments: json.RawMessage(`{"product_id":"P1001"}`)})
			if !errors.Is(err, agentscope.ErrToolNotFound) {
				t.Fatalf("Execute(%q) error = %v; want ErrToolNotFound", name, err)
			}
		})
	}
}

func TestDemoToolsRespectContextCancellation(t *testing.T) {
	registry := mustDemoRegistry(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tool := range []string{"get_product_info", "get_inventory"} {
		t.Run(tool, func(t *testing.T) {
			_, err := registry.Execute(ctx, agentscope.ToolCallRequest{Name: tool, Arguments: json.RawMessage(`{"product_id":"P1001"}`)})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Execute error = %v; want context.Canceled", err)
			}
		})
	}
}
