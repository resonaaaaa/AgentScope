package evaluate

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
)

func parsePointer(path string) ([]string, error) {
	if path == "" {
		return nil, nil
	}
	if !utf8.ValidString(path) || path[0] != '/' {
		return nil, errors.New("path must be a JSON Pointer")
	}
	tokens := strings.Split(path[1:], "/")
	for i, t := range tokens {
		for j := 0; j < len(t); j++ {
			if t[j] == '~' {
				j++
				if j == len(t) || t[j] != '0' && t[j] != '1' {
					return nil, errors.New("path contains an invalid escape")
				}
			}
		}
		tokens[i] = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~")
	}
	return tokens, nil
}

func lookup(v any, tokens []string) (any, bool) {
	for _, token := range tokens {
		switch node := v.(type) {
		case map[string]any:
			var found bool
			v, found = node[token]
			if !found {
				return nil, false
			}
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(node) || strconv.Itoa(index) != token {
				return nil, false
			}
			v = node[index]
		default:
			return nil, false
		}
	}
	return v, true
}

func (r compiledRule) checkJSON(root any, location Location) *Issue {
	value, found := lookup(root, r.tokens)
	if !found {
		return &Issue{AssertionFailed, location, jsonvalue.Summary(r.expected), "missing", "JSON field is missing"}
	}
	if !jsonvalue.Equal(r.expected, value) {
		return &Issue{AssertionFailed, location, jsonvalue.Summary(r.expected), jsonvalue.Summary(value), "JSON values differ"}
	}
	return nil
}
