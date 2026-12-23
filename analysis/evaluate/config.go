package evaluate

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
)

const SchemaVersion = "1.0.0"

// ParseConfig compiles a rule envelope or compact budget into the same rule set.
func ParseConfig(data []byte) (RuleSet, error) {
	value, valid := jsonvalue.Parse(data, false)
	config, ok := value.(map[string]any)
	if !valid || !utf8.Valid(data) || !ok {
		return RuleSet{}, fmt.Errorf("%w: expected a JSON object with unique keys", ErrInvalidRules)
	}
	if _, present := config["schema_version"]; !present {
		var rules []Rule
		for _, key := range slices.Sorted(maps.Keys(config)) {
			typ, ok := map[string]RuleType{"max_models": BudgetModelCalls, "max_tools": BudgetTools, "max_tokens": BudgetTotalTokens}[key]
			n, isNum := config[key].(json.Number)
			limit, err := n.Int64()
			if !ok || !isNum || err != nil {
				return RuleSet{}, ErrInvalidRules
			}
			rules = append(rules, Rule{ID: key, Type: typ, Max: &limit})
		}
		return Compile(rules)
	}
	if config["schema_version"] != SchemaVersion {
		return RuleSet{}, fmt.Errorf("%w: unsupported schema_version", ErrInvalidRules)
	}
	entries, ok := config["rules"].([]any)
	if !ok || len(config) != 2 {
		return RuleSet{}, fmt.Errorf("%w: expected only schema_version and a rules array", ErrInvalidRules)
	}
	for i, entry := range entries {
		fields, ok := entry.(map[string]any)
		if !ok {
			return RuleSet{}, fmt.Errorf("%w: rules[%d] must be an object", ErrInvalidRules, i)
		}
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			v := fields[key]
			switch key {
			case "expected":
				continue
			case "id", "type", "path", "tool":
				s, ok := v.(string)
				if !ok || key == "tool" && !validName(s) {
					return RuleSet{}, fmt.Errorf("%w: rules[%d].%s is invalid", ErrInvalidRules, i, key)
				}
			case "min", "max":
				n, ok := v.(json.Number)
				if _, err := n.Int64(); !ok || err != nil {
					return RuleSet{}, fmt.Errorf("%w: rules[%d].%s must be an integer", ErrInvalidRules, i, key)
				}
			default:
				return RuleSet{}, fmt.Errorf("%w: rules[%d] contains an unknown field", ErrInvalidRules, i)
			}
		}
	}
	var envelope struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return RuleSet{}, fmt.Errorf("%w: malformed rules", ErrInvalidRules)
	}
	return Compile(envelope.Rules)
}
