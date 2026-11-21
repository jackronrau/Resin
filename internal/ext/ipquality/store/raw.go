package store

import (
	"encoding/json"
	"fmt"
	"sort"
	"unicode/utf8"
)

const maxRawSourceBytes = 64 * 1024

func marshalRaw(raw map[string]json.RawMessage) ([]byte, error) {
	bounded := make(map[string]json.RawMessage, len(raw))
	for source, value := range raw {
		if len(value) <= maxRawSourceBytes {
			// Marshaling accounts for escaping that can increase the stored size.
			encoded, err := json.Marshal(value)
			if err != nil {
				return nil, fmt.Errorf("source %q: %w", source, err)
			}
			if len(encoded) <= maxRawSourceBytes {
				bounded[source] = encoded
				continue
			}
		}
		bounded[source] = truncateRaw(value)
	}
	return json.Marshal(bounded)
}

// truncateRaw stores a preview as a JSON string inside a marked object so even a
// cut through a nested value leaves valid JSON. The cap includes JSON escaping.
func truncateRaw(value json.RawMessage) json.RawMessage {
	const header = `{"truncated":true,"prefix":`
	encodePrefix := func(end int) []byte {
		for end > 0 && end < len(value) && !utf8.RuneStart(value[end]) {
			end--
		}
		encoded, _ := json.Marshal(string(value[:end])) // Marshaling a string always succeeds.
		return encoded
	}

	available := maxRawSourceBytes - len(header) - len("}")
	firstTooLong := sort.Search(min(len(value), available)+1, func(end int) bool {
		return len(encodePrefix(end)) > available
	})
	preview := append([]byte(header), encodePrefix(firstTooLong-1)...)
	return append(preview, '}')
}
