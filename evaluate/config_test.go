// Tests strict rule decoding, invalid configurations, Go/JSON equivalence and compiled ownership.
package evaluate

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestInvalidConfigs(t *testing.T) {
	for _, entry := range []string{
		``, `null`, `{}`, `{"id":"x","type":"unknown"}`,
		`{"id":"x","type":"run.status","expected":"running"}`,
		`{"id":"x","type":"run.error_kind","expected":"invented"}`,
		`{"id":"x","type":"output.regex","expected":"[sensitive"}`,
		`{"id":"x","type":"output.json","expected":null}`,
		`{"id":"x","type":"output.json","path":null,"expected":1}`,
		`{"id":"x","type":"output.json","path":"/x~2","expected":1}`,
		`{"id":"x","type":"output.json","path":"bad","expected":1}`,
		`{"id":"x","type":"output.json","path":""}`,
		`{"id":"x","type":"output.json","path":"","expected":{"a":1,"\u0061":2}}`,
		`{"id":"x","type":"output.contains","expected":null}`,
		`{"id":"x","type":"output.contains","expected":"ok","tool":""}`,
		`{"id":"x","type":"tool.required","tool":" x"}`,
		`{"id":"x ","type":"tool.required","tool":"x"}`,
		`{"id":"x","type":"tool.required","tool":"x","expected":null}`,
		`{"id":"x","type":"tool.required","tool":"x","sensitive":true}`,
		`{"id":"x","type":"tool.count","tool":"x"}`,
		`{"id":"x","type":"tool.count","tool":"x","min":2,"max":1}`,
		`{"id":"x","type":"budget.model_calls","max":-1}`,
		`{"id":"x","type":"budget.total_tokens","max":2.5}`,
		`{"id":"x","type":"budget.total_tokens","max":null}`,
		`{"id":"x","type":"budget.total_tokens","max":1,"max":0}`,
		`{"id":"x","type":"budget.total_tokens","max":1},{"id":"x","type":"budget.model_calls","max":1}`,
	} {
		_, err := ParseConfig([]byte(`{"schema_version":"1.0.0","rules":[` + entry + `]}`))
		if !errors.Is(err, ErrInvalidRules) || strings.Contains(err.Error(), "sensitive") {
			t.Errorf("configuration %s: %v", entry, err)
		}
	}
	for _, config := range []string{`{}`, `{"schema_version":"2.0.0","rules":[]}`, `{"schema_version":"1.0.0","rules":[]}{}`, `{"schema_version":"1.0.0","rules":null}`} {
		if _, err := ParseConfig([]byte(config)); !errors.Is(err, ErrInvalidRules) {
			t.Fatal(config)
		}
	}
}

func TestCompileAndParseConfig(t *testing.T) {
	trace := sample(t, "snapshot-v1")
	trace.Run.Output.Content = "null"
	rules := []Rule{
		{ID: "root", Type: OutputJSON, Path: new(""), Expected: json.RawMessage("null")},
		{ID: "zero", Type: BudgetModelCalls, Max: new(int64(0))},
	}
	set := compile(t, rules...)
	parsed, err := ParseConfig([]byte(`{"schema_version":"1.0.0","rules":[{"id":"root","type":"output.json","path":"","expected":null},{"id":"zero","type":"budget.model_calls","max":0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	*rules[0].Path = "/changed"
	rules[0].Expected[0] = 'X'
	*rules[1].Max = 20
	a := check(t, trace, set, "", "")
	b := check(t, trace, parsed, "", "")
	if !reflect.DeepEqual(a, b) {
		t.Fatal("compiled rule set changed")
	}
}
