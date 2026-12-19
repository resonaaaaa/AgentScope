package diff

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/resonaaaaa/AgentScope/internal/jsonvalue"
)

type value struct {
	data    any
	summary string
}

func (v value) label() string {
	if v.summary == "" {
		return "unset"
	}
	return v.summary
}

func (v value) equal(other value) bool {
	return v.summary == other.summary && jsonvalue.Equal(v.data, other.data)
}

func text(v string) value { return value{v, fmt.Sprintf("string (%d bytes)", len(v))} }
func count(n int) value   { return value{n, fmt.Sprintf("%d items", n)} }

func number[T int | float64](v *T) value {
	if v == nil {
		return value{}
	}
	return value{*v, "number"}
}

func businessJSON(data json.RawMessage) (value, error) {
	if data == nil {
		return value{}, nil
	}
	parsed, ok := jsonvalue.Parse(data, false)
	if !ok {
		return value{}, errors.New("invalid JSON")
	}
	return value{jsonvalue.NormalizeNumbers(parsed), jsonvalue.Summary(parsed)}, nil
}
