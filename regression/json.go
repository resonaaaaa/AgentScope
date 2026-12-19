package regression

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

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
