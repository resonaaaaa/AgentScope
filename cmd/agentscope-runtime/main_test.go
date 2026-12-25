package main

import (
	"strings"
	"testing"

	d "github.com/resonaaaaa/AgentScope/runtime/domain"
)

func TestParseOperatorTokens(t *testing.T) {
	owners := map[string]string{"owner-tok": "team-a"}
	workers := map[string]string{"worker-tok": "worker-a"}

	t.Run("empty disables admin", func(t *testing.T) {
		ops, err := parseOperatorTokens("", owners, workers)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ops != nil {
			t.Fatalf("expected nil map, got %v", ops)
		}
	})

	t.Run("valid read, drain, and observability-only operators", func(t *testing.T) {
		raw := `{
			"op-read": {"operator_id": "ops-viewer", "permissions": ["workers:read"]},
			"op-obs": {"operator_id": "ops-obs", "permissions": ["observability:read"]},
			"op-admin": {"operator_id": "ops-admin", "permissions": ["workers:read", "workers:drain", "observability:read"]}
		}`
		ops, err := parseOperatorTokens(raw, owners, workers)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(ops) != 3 {
			t.Fatalf("expected 3 operators, got %d", len(ops))
		}
		if !ops["op-obs"].HasPermission(d.PermissionObservabilityRead) || ops["op-obs"].HasPermission(d.PermissionWorkersRead) {
			t.Fatalf("unexpected obs permissions: %+v", ops["op-obs"])
		}
		if !ops["op-read"].HasPermission(d.PermissionWorkersRead) || ops["op-read"].HasPermission(d.PermissionWorkersDrain) {
			t.Fatalf("unexpected read permissions: %+v", ops["op-read"])
		}
		if !ops["op-admin"].HasPermission(d.PermissionWorkersRead) || !ops["op-admin"].HasPermission(d.PermissionWorkersDrain) || !ops["op-admin"].HasPermission(d.PermissionObservabilityRead) {
			t.Fatalf("unexpected admin permissions: %+v", ops["op-admin"])
		}
	})

	cases := []struct {
		name string
		raw  string
	}{
		{"empty object", `{}`},
		{"not object", `[]`},
		{"duplicate token key", `{"op-1":{"operator_id":"a","permissions":["workers:read"]},"op-1":{"operator_id":"b","permissions":["workers:read"]}}`},
		{"unknown field", `{"op-1":{"operator_id":"a","permissions":["workers:read"],"extra":1}}`},
		{"empty token", `{"":{"operator_id":"a","permissions":["workers:read"]}}`},
		{"whitespace token", `{"op 1":{"operator_id":"a","permissions":["workers:read"]}}`},
		{"overlap owner token", `{"owner-tok":{"operator_id":"a","permissions":["workers:read"]}}`},
		{"overlap worker token", `{"worker-tok":{"operator_id":"a","permissions":["workers:read"]}}`},
		{"empty operator id", `{"op-1":{"operator_id":"","permissions":["workers:read"]}}`},
		{"leading space operator id", `{"op-1":{"operator_id":" ops","permissions":["workers:read"]}}`},
		{"overlong operator id", `{"op-1":{"operator_id":"` + strings.Repeat("a", 65) + `","permissions":["workers:read"]}}`},
		{"empty permissions", `{"op-1":{"operator_id":"ops","permissions":[]}}`},
		{"unknown permission", `{"op-1":{"operator_id":"ops","permissions":["workers:read","workers:kill"]}}`},
		{"duplicate permission", `{"op-1":{"operator_id":"ops","permissions":["workers:read","workers:read"]}}`},
		{"drain without read", `{"op-1":{"operator_id":"ops","permissions":["workers:drain"]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseOperatorTokens(tc.raw, owners, workers); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
