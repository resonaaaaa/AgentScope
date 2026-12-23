package agentscope

import (
	"context"
	"errors"
	"testing"
)

func TestToolRegistryRegisterAndExecute(t *testing.T) {
	tr := NewToolRegistry()
	fn := ToolExecutorFunc(func(ctx context.Context, c ToolCallRequest) (ToolResult, error) {
		return ToolResult{Output: c.Arguments}, nil
	})
	d := ToolDefinition{Name: "lookup", Parameters: []byte("{}")}
	for _, bad := range []ToolDefinition{{Name: "", Parameters: d.Parameters}, {Name: " lookup", Parameters: d.Parameters}, {Name: "lookup", Parameters: []byte("[]")}} {
		if !errors.Is(tr.Register(bad, fn), ErrInvalidToolDefinition) {
			t.Fatal(bad)
		}
	}
	if tr.Register(d, nil) != ErrInvalidToolDefinition || tr.Register(d, fn) != nil || tr.Register(d, fn) != ErrToolAlreadyRegistered {
		t.Fatal("register")
	}
	d.Parameters[0] = '!'
	tr.Definitions()[0].Parameters[0] = '!'
	if string(tr.Definitions()[0].Parameters) != "{}" {
		t.Fatal("mutable definition")
	}
	req := ToolCallRequest{Name: "missing", Arguments: []byte("{ }")}
	if _, err := tr.Execute(t.Context(), req); !errors.Is(err, ErrToolNotFound) {
		t.Fatal(err)
	}
	req.Name = "lookup"
	if got, err := tr.Execute(t.Context(), req); err != nil || string(got.Output) != "{ }" {
		t.Fatal(err)
	}
}
