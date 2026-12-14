package snapshotfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/resonaaaaa/AgentScope/recording"
	"github.com/theory/jsonpath"
	"github.com/theory/jsonpath/spec"
)

const DefaultMaxTextBytes = 4096
const truncatedMarker = "...[TRUNCATED]"
const replacement = "[REDACTED]"

type RedactionRule struct {
	Target string `json:"target"`
	Path   string `json:"path"`
}

type RedactionPolicy struct {
	Rules []RedactionRule `json:"rules"`
}

type DiagnosticOptions struct {
	Redaction    RedactionPolicy
	Truncate     []RedactionRule
	MaxTextBytes *int
	Credentials  []string
}

var credentialText = regexp.MustCompile("(?i)(\\b(?:bearer|basic)[ \\t]+[a-z0-9._~+/=-]{4,}|\\b(?:sk-[a-z0-9_-]{6,}|gh[pousr]_[a-z0-9_]{8,}|github_pat_[a-z0-9_]{8,}|AKIA[A-Z0-9]{16})\\b|\\b(?:api[_ -]?key|access[_ -]?token|password|client[_ -]?secret|authorization|database[_ -]?url|mysql[_ -]?dsn)\\s*[\"']?\\s*[:=]\\s*[\"']?[^\\s\"',;}]+)")
var credentialDSN = regexp.MustCompile("[a-zA-Z0-9_.-]+:[^\\s\"'@]+@(?:tcp\\(|unix\\(|[a-zA-Z0-9])")

func credentialKey(key string) bool {
	k := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, key)
	switch k {
	case "apikey", "token", "secret", "password", "passwd", "pwd", "authorization", "proxyauthorization",
		"accesstoken", "refreshtoken", "authtoken", "credential", "credentials", "clientsecret", "privatekey",
		"cookie", "setcookie", "databaseurl", "mysqltestdsn", "mysqldsn", "dsn":
		return true
	}
	for _, suffix := range []string{"apikey", "password", "accesstoken", "refreshtoken", "authtoken", "clientsecret", "privatekey", "mysqldsn", "mysqltestdsn", "secretkey", "databaseurl"} {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

func sensitive(text string, credentials []string) bool {
	for _, secret := range credentials {
		if secret != "" && strings.Contains(text, secret) {
			return true
		}
	}
	return credentialText.MatchString(text) || credentialDSN.MatchString(text)
}

// ProtectText masks a display value when it contains a recognized credential.
func ProtectText(text string, credentials ...string) string {
	if sensitive(text, credentials) {
		return replacement
	}
	return text
}

// Scan tokens to see every open JSON member, including duplicate keys.
func containsCredentials(decoder *json.Decoder, key string, credentials []string) (bool, error) {
	value, err := decoder.Token()
	if err != nil {
		return false, err
	}
	if credentialKey(key) && value != nil && value != replacement && value != "" {
		return true, nil
	}
	if text, ok := value.(string); ok {
		return sensitive(text, credentials), nil
	}
	if value != json.Delim('{') && value != json.Delim('[') {
		return false, nil
	}
	for decoder.More() {
		name := ""
		if value == json.Delim('{') {
			token, err := decoder.Token()
			if err != nil {
				return false, err
			}
			name = token.(string)
			if sensitive(name, credentials) {
				return true, nil
			}
		}
		found, err := containsCredentials(decoder, name, credentials)
		if found || err != nil {
			return found, err
		}
	}
	_, err = decoder.Token()
	return false, err
}

func decodeTree(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var tree any
	err := decoder.Decode(&tree)
	return tree, err
}

func replaceValue(value any) any {
	switch v := value.(type) {
	case string:
		return replacement
	case json.Number:
		return json.Number("0")
	case bool:
		return false
	case map[string]any:
		for k, x := range v {
			v[k] = replaceValue(x)
		}
	case []any:
		for i, x := range v {
			v[i] = replaceValue(x)
		}
	}
	return value
}

func validTarget(target string) bool {
	switch target {
	case "run.config", "run.output", "model.request", "model.response", "tool.input", "tool.output", "run.input":
		return true
	}
	return false
}

func textLimit(n int) bool { return n == 0 || n >= len(truncatedMarker) }

type compiledRule struct {
	target string
	path   *jsonpath.Path
}

func compileRules(rules []RedactionRule) ([]compiledRule, error) {
	result := make([]compiledRule, 0, len(rules))
	for i, rule := range rules {
		if !validTarget(rule.Target) {
			return nil, fmt.Errorf("rule %d has unknown target", i+1)
		}
		path, err := jsonpath.Parse(rule.Path)
		if err != nil {
			return nil, fmt.Errorf("rule %d has invalid RFC 9535 JSONPath", i+1)
		}
		result = append(result, compiledRule{rule.Target, path})
	}
	return result, nil
}

func ValidateOptions(options DiagnosticOptions) error {
	if options.MaxTextBytes != nil && !textLimit(*options.MaxTextBytes) {
		return errors.New("invalid text byte limit")
	}
	if _, err := compileRules(options.Redaction.Rules); err != nil {
		return err
	}
	_, err := compileRules(options.Truncate)
	return err
}

func protect(snapshot recording.Snapshot, options DiagnosticOptions) ([]byte, error) {
	max := DefaultMaxTextBytes
	if options.MaxTextBytes != nil {
		max = *options.MaxTextBytes
	}
	if !textLimit(max) {
		return nil, errors.New("invalid text byte limit")
	}
	redaction, err := compileRules(options.Redaction.Rules)
	if err != nil {
		return nil, err
	}
	truncation, err := compileRules(options.Truncate)
	if err != nil {
		return nil, err
	}
	data, err := encodePayload(snapshot)
	if err != nil {
		return nil, err
	}
	value, err := decodeTree(data)
	if err != nil {
		return nil, err
	}
	tree := value.(map[string]any)

	redacted := make(pathSet)
	truncated := make(pathSet)
	if _, err := protectCredentials(tree, nil, "", options.Credentials, redacted); err != nil {
		return nil, err
	}
	for _, path := range selectPaths(tree, redaction) {
		replaceAt(tree, path, replaceValue)
		redacted.add(path)
	}
	if max > 0 {
		selected := selectPaths(tree, truncation)
		truncateDefaults(tree, nil, max, truncated)
		for _, path := range selected {
			replaceAt(tree, path, func(v any) any {
				if text, ok := v.(string); ok {
					return truncateText(text, path, max, truncated)
				}
				return v
			})
		}
	}

	tree["diagnostic"] = DiagnosticMetadata{
		PolicyVersion: "1", MaxTextBytes: max, RedactedPaths: redacted.sorted(), TruncatedPaths: truncated.sorted(),
	}
	return json.Marshal(tree)
}

type pathSet map[ProcessedPath]struct{}

func (paths pathSet) add(path spec.NormalizedPath) {
	paths[ProcessedPath{Target: targetOf(path), Path: path.String()}] = struct{}{}
}

func (paths pathSet) sorted() []ProcessedPath {
	out := make([]ProcessedPath, 0, len(paths))
	for path := range paths {
		out = append(out, path)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func targetOf(path spec.NormalizedPath) string {
	if len(path) >= 2 && path[0] == spec.Name("run") {
		if field, ok := path[1].(spec.Name); ok {
			switch field {
			case "config", "output", "input", "error", "recording_error":
				return "run." + string(field)
			}
		}
		return "run"
	}
	if len(path) >= 4 && path[0] == spec.Name("events") && path[2] == spec.Name("payload") {
		switch path[3] {
		case spec.Name("model_input"):
			return "model.request"
		case spec.Name("model_output"):
			return "model.response"
		case spec.Name("tool_input"):
			return "tool.input"
		case spec.Name("tool_output"):
			return "tool.output"
		case spec.Name("output"):
			return "run.output"
		case spec.Name("error"):
			return "event.error"
		}
	}
	return "event"
}

func appended(parent spec.NormalizedPath, child ...spec.NormalSelector) spec.NormalizedPath {
	path := make(spec.NormalizedPath, len(parent), len(parent)+len(child))
	copy(path, parent)
	return append(path, child...)
}

func protectCredentials(v any, path spec.NormalizedPath, key string, credentials []string, hits pathSet) (any, error) {
	if credentialKey(key) && v != nil && v != "" && v != replacement {
		if err := checkKeys(v, credentials); err != nil {
			return nil, err
		}
		hits.add(path)
		return replaceValue(v), nil
	}
	switch node := v.(type) {
	case string:
		if sensitive(node, credentials) {
			hits.add(path)
			return replacement, nil
		}
	case map[string]any:
		for k, x := range node {
			if sensitive(k, credentials) {
				return nil, ErrCredentials
			}
			y, err := protectCredentials(x, appended(path, spec.Name(k)), k, credentials, hits)
			if err != nil {
				return nil, err
			}
			node[k] = y
		}
	case []any:
		for i, x := range node {
			y, err := protectCredentials(x, appended(path, spec.Index(i)), "", credentials, hits)
			if err != nil {
				return nil, err
			}
			node[i] = y
		}
	}
	return v, nil
}

func checkKeys(v any, credentials []string) error {
	switch node := v.(type) {
	case map[string]any:
		for k, x := range node {
			if sensitive(k, credentials) {
				return ErrCredentials
			}
			if err := checkKeys(x, credentials); err != nil {
				return err
			}
		}
	case []any:
		for _, x := range node {
			if err := checkKeys(x, credentials); err != nil {
				return err
			}
		}
	}
	return nil
}

type document struct {
	value any
	path  spec.NormalizedPath
}

func documents(tree map[string]any, target string) []document {
	run := tree["run"].(map[string]any)
	out := []document{}
	if field, ok := strings.CutPrefix(target, "run."); ok {
		if value, ok := run[field]; ok {
			out = append(out, document{value, spec.Normalized(spec.Name("run"), spec.Name(field))})
		}
		if field != "output" {
			return out
		}
	}
	fields := map[string]string{"run.output": "output", "model.request": "model_input", "model.response": "model_output", "tool.input": "tool_input", "tool.output": "tool_output"}
	if field := fields[target]; field != "" {
		for i, e := range tree["events"].([]any) {
			payload := e.(map[string]any)["payload"].(map[string]any)
			if value, ok := payload[field]; ok {
				out = append(out, document{value, spec.Normalized(spec.Name("events"), spec.Index(i), spec.Name("payload"), spec.Name(field))})
			}
		}
	}
	return out
}

func selectPaths(tree map[string]any, rules []compiledRule) []spec.NormalizedPath {
	selected := make(map[string]spec.NormalizedPath)
	for _, rule := range rules {
		for _, doc := range documents(tree, rule.target) {
			for _, node := range rule.path.SelectLocated(doc.value) {
				path := appended(doc.path, node.Path...)
				selected[path.String()] = path
			}
		}
	}
	paths := make([]spec.NormalizedPath, 0, len(selected))
	for _, path := range selected {
		paths = append(paths, path)
	}
	sort.Slice(paths, func(i, j int) bool { return paths[i].Compare(paths[j]) < 0 })
	return paths
}

func replaceAt(tree any, path spec.NormalizedPath, fn func(any) any) any {
	if len(path) == 0 {
		return fn(tree)
	}
	switch selector := path[0].(type) {
	case spec.Name:
		obj := tree.(map[string]any)
		obj[string(selector)] = replaceAt(obj[string(selector)], path[1:], fn)
	case spec.Index:
		arr := tree.([]any)
		arr[int(selector)] = replaceAt(arr[int(selector)], path[1:], fn)
	}
	return tree
}

func isDefaultText(path spec.NormalizedPath) bool {
	if len(path) == 0 {
		return false
	}
	field := path[len(path)-1]
	target := targetOf(path)
	switch target {
	case "run.input":
		return len(path) == 2
	case "run.output":
		return (len(path) == 3 || len(path) == 5) && field == spec.Name("content")
	case "model.request":
		return len(path) == 7 && ((path[4] == spec.Name("messages") && field == spec.Name("content")) ||
			(path[4] == spec.Name("tools") && field == spec.Name("description")))
	case "model.response":
		return len(path) == 6 && path[4] == spec.Name("message") && field == spec.Name("content")
	case "run.error", "run.recording_error", "event.error":
		return field == spec.Name("message")
	case "tool.output":
		return len(path) == 4
	}
	return false
}

func truncateDefaults(v any, path spec.NormalizedPath, max int, hits pathSet) any {
	switch node := v.(type) {
	case map[string]any:
		for key, value := range node {
			node[key] = truncateDefaults(value, appended(path, spec.Name(key)), max, hits)
		}
	case []any:
		for i, value := range node {
			node[i] = truncateDefaults(value, appended(path, spec.Index(i)), max, hits)
		}
	case string:
		if isDefaultText(path) {
			return truncateText(node, path, max, hits)
		}
	}
	return v
}

func truncateText(text string, path spec.NormalizedPath, max int, hits pathSet) string {
	if len(text) <= max {
		return text
	}
	hits.add(path)
	return truncateUTF8(text, max)
}

// DisplayText masks credentials before shortening report labels.
func DisplayText(text string, credentials ...string) string {
	text = ProtectText(text, credentials...)
	if len(text) <= DefaultMaxTextBytes {
		return text
	}
	return truncateUTF8(text, DefaultMaxTextBytes)
}

func truncateUTF8(text string, max int) string {
	end := max - len(truncatedMarker)
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + truncatedMarker
}

func validateMetadata(meta DiagnosticMetadata, data []byte) error {
	if meta.PolicyVersion != "1" || !textLimit(meta.MaxTextBytes) {
		return errors.New("unsupported diagnostic policy or limit")
	}
	tree, err := decodeTree(data)
	if err != nil {
		return err
	}
	delete(tree.(map[string]any), "diagnostic")
	for _, paths := range [][]ProcessedPath{meta.RedactedPaths, meta.TruncatedPaths} {
		seen := make(pathSet)
		for _, entry := range paths {
			if _, ok := seen[entry]; ok {
				return errors.New("duplicate diagnostic path")
			}
			seen[entry] = struct{}{}
			query, err := jsonpath.Parse(entry.Path)
			if err != nil {
				return errors.New("invalid diagnostic path")
			}
			nodes := query.SelectLocated(tree)
			if len(nodes) != 1 || nodes[0].Path.String() != entry.Path || targetOf(nodes[0].Path) != entry.Target {
				return errors.New("diagnostic path does not identify its declared target")
			}
		}
	}
	return nil
}
