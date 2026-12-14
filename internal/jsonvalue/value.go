package jsonvalue

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strings"
)

type unset struct{}

// Parse preserves number literals and rejects repeated keys in each object.
func Parse(data []byte, optional bool) (any, bool) {
	if optional && len(data) == 0 {
		return unset{}, true
	}
	if !json.Valid(data) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return readValue(decoder)
}

func readValue(decoder *json.Decoder) (any, bool) {
	token, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	switch token {
	case json.Delim('{'):
		object := make(map[string]any)
		for decoder.More() {
			token, err := decoder.Token()
			key, ok := token.(string)
			if err != nil || !ok {
				return nil, false
			}
			if _, exists := object[key]; exists {
				return nil, false
			}
			value, ok := readValue(decoder)
			if !ok {
				return nil, false
			}
			object[key] = value
		}
		_, err := decoder.Token()
		return object, err == nil
	case json.Delim('['):
		array := make([]any, 0)
		for decoder.More() {
			item, ok := readValue(decoder)
			if !ok {
				return nil, false
			}
			array = append(array, item)
		}
		_, err := decoder.Token()
		return array, err == nil
	default:
		return token, true
	}
}

// Equal compares parsed values. Call NormalizeNumbers first for numeric value equality.
func Equal(a, b any) bool { return reflect.DeepEqual(a, b) }

// Summary describes the root type and size without exposing business data.
func Summary(value any) string {
	switch v := value.(type) {
	case unset:
		return "unset"
	case map[string]any:
		return fmt.Sprintf("JSON object (%d fields)", len(v))
	case []any:
		return fmt.Sprintf("JSON array (%d items)", len(v))
	case string:
		return fmt.Sprintf("string (%d bytes)", len(v))
	case json.Number:
		return "JSON number"
	case bool:
		return "JSON boolean"
	case nil:
		return "JSON null"
	default:
		return "JSON value"
	}
}

// NormalizeNumbers canonicalizes decimals in a freshly parsed tree.
func NormalizeNumbers(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			v[key] = NormalizeNumbers(item)
		}
	case []any:
		for i, item := range v {
			v[i] = NormalizeNumbers(item)
		}
	case json.Number:
		return normalizeNumber(v)
	}
	return value
}

func normalizeNumber(n json.Number) json.Number {
	mantissa, exp, _ := strings.Cut(strings.ToLower(n.String()), "e")
	digits := strings.TrimPrefix(mantissa, "-")
	whole, fraction, _ := strings.Cut(digits, ".")
	digits = strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return "0"
	}
	significant := strings.TrimRight(digits, "0")
	// Adjust the exponent without expanding its magnitude into a large integer.
	var exponent, shift big.Int
	if exp != "" {
		exponent.SetString(exp, 10)
	}
	shift.SetInt64(int64(len(digits) - len(significant) - len(fraction)))
	exponent.Add(&exponent, &shift)
	if strings.HasPrefix(mantissa, "-") {
		significant = "-" + significant
	}
	return json.Number(significant + "e" + exponent.String())
}
