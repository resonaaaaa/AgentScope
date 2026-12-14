// Package regression evaluates recorded runs and aggregates regression cases.
package regression

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/evaluate"
)

const SchemaVersion = "1.0.0"

var ErrInvalidSuite = errors.New("invalid regression suite")

type SourceKind string

const (
	RunSource      SourceKind = "run"
	SnapshotSource SourceKind = "snapshot"
)

// Source identifies a stored run or a Replay Snapshot file.
type Source struct {
	Kind  SourceKind
	RunID string
	Path  string
}

type suiteCase struct {
	id        string
	candidate Source
	baseline  *Source
	rules     evaluate.RuleSet
}

// Suite is a compiled, reusable set of historical regression cases.
type Suite struct{ cases []suiteCase }

// NeedsMySQL reports whether any candidate or baseline is a stored run.
func (s Suite) NeedsMySQL() bool {
	for _, c := range s.cases {
		if c.candidate.Kind == RunSource || c.baseline != nil && c.baseline.Kind == RunSource {
			return true
		}
	}
	return false
}

// ParseSuite validates all cases and compiles rule sets before any source is opened.
func ParseSuite(data []byte) (Suite, error) {
	if !utf8.Valid(data) || !json.Valid(data) {
		return Suite{}, fmt.Errorf("%w: expected one UTF-8 JSON object", ErrInvalidSuite)
	}
	fields, err := object(data, "schema_version", "rule_sets", "cases")
	if err != nil {
		return Suite{}, fmt.Errorf("%w: %w", ErrInvalidSuite, err)
	}
	if version, _ := stringField(fields["schema_version"]); version != SchemaVersion {
		return Suite{}, fmt.Errorf("%w: unsupported schema_version", ErrInvalidSuite)
	}
	rules, err := compileSets(fields["rule_sets"])
	if err != nil {
		return Suite{}, fmt.Errorf("%w: %w", ErrInvalidSuite, err)
	}
	cases, err := compileCases(fields["cases"], rules)
	if err != nil {
		return Suite{}, fmt.Errorf("%w: %w", ErrInvalidSuite, err)
	}
	return Suite{cases: cases}, nil
}

// object checks exact field names without decoding a nested rule configuration.
func object(data json.RawMessage, keys ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return nil, errors.New("expected an object")
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return nil, errors.New("invalid object key")
		}
		allowed := false
		for _, name := range keys {
			if name == key {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, errors.New("unknown object field")
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate %s field", key)
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, fmt.Errorf("invalid %s field", key)
		}
		fields[key] = value
	}
	return fields, nil
}

func stringField(data json.RawMessage) (string, bool) {
	var value string
	if json.Unmarshal(data, &value) != nil || value == "" || strings.TrimSpace(value) != value {
		return "", false
	}
	return value, true
}

func compileSets(data json.RawMessage) (map[string]evaluate.RuleSet, error) {
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil || len(entries) == 0 {
		return nil, errors.New("rule_sets must be a nonempty array")
	}
	sets := make(map[string]evaluate.RuleSet, len(entries))
	for i, entry := range entries {
		fields, err := object(entry, "id", "config")
		if err != nil {
			return nil, fmt.Errorf("rule_sets[%d]: %w", i, err)
		}
		id, ok := stringField(fields["id"])
		if _, exists := sets[id]; !ok || exists {
			return nil, fmt.Errorf("rule_sets[%d].id must be valid and unique", i)
		}
		set, err := evaluate.ParseConfig(fields["config"])
		if err != nil {
			return nil, fmt.Errorf("rule_sets[%d].config: %w", i, err)
		}
		sets[id] = set
	}
	return sets, nil
}

func compileCases(data json.RawMessage, sets map[string]evaluate.RuleSet) ([]suiteCase, error) {
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil || len(entries) == 0 {
		return nil, errors.New("cases must be a nonempty array")
	}
	cases := make([]suiteCase, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for i, entry := range entries {
		fields, err := object(entry, "id", "candidate", "baseline", "rule_set")
		if err != nil {
			return nil, fmt.Errorf("cases[%d]: %w", i, err)
		}
		id, ok := stringField(fields["id"])
		if !ok || seen[id] {
			return nil, fmt.Errorf("cases[%d].id must be valid and unique", i)
		}
		seen[id] = true
		ref, _ := stringField(fields["rule_set"])
		rules, ok := sets[ref]
		if !ok {
			return nil, fmt.Errorf("cases[%d].rule_set must reference a declared rule set", i)
		}
		candidate, err := parseSource(fields["candidate"])
		if err != nil {
			return nil, fmt.Errorf("cases[%d].candidate: %w", i, err)
		}
		c := suiteCase{id: id, candidate: candidate, rules: rules}
		if raw, present := fields["baseline"]; present {
			baseline, err := parseSource(raw)
			if err != nil {
				return nil, fmt.Errorf("cases[%d].baseline: %w", i, err)
			}
			c.baseline = &baseline
		}
		cases = append(cases, c)
	}
	return cases, nil
}

func parseSource(data json.RawMessage) (Source, error) {
	fields, err := object(data, "kind", "path", "run_id")
	if err != nil {
		return Source{}, err
	}
	kind, _ := stringField(fields["kind"])
	source := Source{Kind: SourceKind(kind)}
	if len(fields) != 2 {
		return Source{}, errors.New("source requires kind and exactly one selector")
	}
	switch source.Kind {
	case RunSource:
		id, ok := stringField(fields["run_id"])
		if !ok || len(id) > 255 {
			return Source{}, errors.New("invalid run_id")
		}
		source.RunID = id
	case SnapshotSource:
		var path string
		if json.Unmarshal(fields["path"], &path) != nil || strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) {
			return Source{}, errors.New("invalid snapshot path")
		}
		source.Path = path
	default:
		return Source{}, errors.New("kind must be run or snapshot")
	}
	return source, nil
}
