package extconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

// ApplyPatch applies a JSON object to a deep copy of cur. Call Validate on the
// result to normalize values and check constraints on the merged configuration.
func ApplyPatch(cur *Config, raw []byte) (*Config, error) {
	object, err := decodeObject("", raw)
	if err != nil {
		return nil, err
	}
	if cur == nil {
		return nil, &ValidationError{Message: "current configuration is required"}
	}
	next := cur.Clone()
	fields := next.fields()
	for _, field := range slices.Sorted(maps.Keys(object)) {
		dst, ok := fields[field]
		if !ok {
			return nil, &ValidationError{Field: field, Message: "unknown field"}
		}
		if err := decodeField(field, object[field], dst); err != nil {
			return nil, err
		}
	}
	return next, nil
}

func decodeObject(field string, raw []byte) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, &ValidationError{Field: field, Message: "must be a JSON object"}
	}
	return object, nil
}

func decodeValue(field string, raw []byte, dst any) error {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return &ValidationError{Field: field, Message: "must not be null"}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return &ValidationError{Field: field, Message: err.Error()}
	}
	return nil
}

func decodeField(field string, raw []byte, dst any) error {
	switch dst := dst.(type) {
	case *[]string:
		var items []json.RawMessage
		if err := decodeValue(field, raw, &items); err != nil {
			return err
		}
		values := make([]string, len(items))
		for i, item := range items {
			if err := decodeValue(fmt.Sprintf("%s[%d]", field, i), item, &values[i]); err != nil {
				return err
			}
		}
		*dst = values
		return nil
	default:
		return decodeValue(field, raw, dst)
	}
}
