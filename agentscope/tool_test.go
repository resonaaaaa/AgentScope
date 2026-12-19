// Test coverage:
// - Tool registration, execution, duplicate and missing tools.
// - Name, schema, and executor validation; stable definition order and copies.
package agentscope

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

type toolExecutorFunc func(context.Context, json.RawMessage) (json.RawMessage, error)

func (f toolExecutorFunc) Execute(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
	return f(ctx, arguments)
}

func registeredTool(name string, executor LegacyToolExecutor) RegisteredTool {
	return RegisteredTool{
		Definition: ToolDefinition{Name: name, Parameters: json.RawMessage(`{"type":"object"}`)},
		Executor:   executor,
	}
}

// this test checks that Register and Execute work together, and that the context and arguments are passed through to the executor.
func TestToolRegistryRegisterAndExecute(t *testing.T) {
	var registry LegacyToolRegistry
	ctx := context.WithValue(context.Background(), struct{}{}, "request")
	arguments := json.RawMessage(`{"id":"P1001"}`)
	result := json.RawMessage(`{"name":"Product"}`)
	called := false
	tool := registeredTool("get_product_info", toolExecutorFunc(func(gotCtx context.Context, gotArguments json.RawMessage) (json.RawMessage, error) {
		called = true
		if gotCtx != ctx || !reflect.DeepEqual(gotArguments, arguments) {
			t.Errorf("Execute received context %v and arguments %s", gotCtx, gotArguments)
		}
		return result, nil
	}))
	if err := registry.Register(tool); err != nil {
		t.Fatalf("Register: %v", err)
	}
	got, err := registry.Execute(ctx, tool.Definition.Name, arguments)
	if err != nil || !called || !reflect.DeepEqual(got, result) {
		t.Fatalf("Execute = %s, %v; called = %v", got, err, called)
	}
}

// this test checks that Register rejects duplicate tool names, and that the first registered tool is still used.
func TestToolRegistryDuplicateRegistration(t *testing.T) {
	var registry LegacyToolRegistry
	first := registeredTool("search", toolExecutorFunc(func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`"first"`), nil
	}))
	if err := registry.Register(first); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	if err := registry.Register(registeredTool("search", toolExecutorFunc(func(context.Context, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`"second"`), nil
	}))); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
	got, err := registry.Execute(context.Background(), "search", json.RawMessage(`{}`))
	if err != nil || string(got) != `"first"` {
		t.Fatalf("duplicate registration replaced original: %s, %v", got, err)
	}
}

// this test checks that Execute returns an error when a tool is not found.
func TestToolRegistryUnknownTool(t *testing.T) {
	var registry LegacyToolRegistry
	_, err := registry.Execute(context.Background(), "missing", json.RawMessage(`{}`))
	if !errors.Is(err, ErrToolNotFound) {
		t.Fatalf("Execute error = %v; want ErrToolNotFound", err)
	}
}

// this test checks that Register rejects invalid tool names, and that the registry remains empty.
func TestToolRegistryInvalidName(t *testing.T) {
	for _, name := range []string{"", " \t", " lookup", "lookup "} {
		t.Run(name, func(t *testing.T) {
			var registry LegacyToolRegistry
			if err := registry.Register(registeredTool(name, toolExecutorFunc(func(context.Context, json.RawMessage) (json.RawMessage, error) {
				return nil, nil
			}))); err == nil {
				t.Fatal("empty tool name was accepted")
			}
			if len(registry.Definitions()) != 0 {
				t.Fatal("rejected tool was registered")
			}
		})
	}
}

// this test checks that Definitions returns a sorted copy of the definitions, and that the returned definitions are independent of the registry.
func TestToolRegistryDefinitionsSortedAndIndependent(t *testing.T) {
	var registry LegacyToolRegistry
	executor := toolExecutorFunc(func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil })
	for _, name := range []string{"zeta", "alpha", "middle"} {
		tool := registeredTool(name, executor)
		if err := registry.Register(tool); err != nil {
			t.Fatalf("Register %q: %v", name, err)
		}
		tool.Definition.Parameters[0] = '[' // Registration must copy caller-owned bytes.
	}
	for range 3 {
		definitions := registry.Definitions()
		got := []string{definitions[0].Name, definitions[1].Name, definitions[2].Name}
		if !reflect.DeepEqual(got, []string{"alpha", "middle", "zeta"}) {
			t.Fatalf("definition order = %v", got)
		}
		if string(definitions[0].Parameters) != `{"type":"object"}` {
			t.Fatalf("registered schema was changed: %s", definitions[0].Parameters)
		}
		definitions[0].Name = "changed"
		definitions[0].Parameters[0] = '[' // Returned bytes must also be independent.
	}
}

// this test checks that Register rejects invalid JSON schema, and that the registry remains empty.
func TestToolRegistryRejectsInvalidSchemaJSON(t *testing.T) {
	for _, schema := range []json.RawMessage{nil, json.RawMessage(`{"type":`)} {
		var registry LegacyToolRegistry
		tool := registeredTool("search", toolExecutorFunc(func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, nil }))
		tool.Definition.Parameters = schema
		if err := registry.Register(tool); err == nil {
			t.Fatalf("Register accepted invalid JSON: %q", schema)
		}
		if len(registry.Definitions()) != 0 {
			t.Fatal("invalid tool was registered")
		}
	}
}

func TestToolRegistryRejectsNilExecutor(t *testing.T) {
	var registry LegacyToolRegistry
	if err := registry.Register(registeredTool("search", nil)); err == nil {
		t.Fatal("Register accepted nil executor")
	}
}
