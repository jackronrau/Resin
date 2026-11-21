package scoring

import (
	"maps"
	"slices"
	"strings"
	"unicode"
)

const (
	mobile      = "mobile"
	hosting     = "hosting"
	residential = "residential"
	business    = "business"
)

// UsageVote records a source's usage classification. An empty string is unknown.
type UsageVote struct {
	Source string
	Usage  string
}

// Vote returns the highest-precedence known usage and reports whether known votes differ.
func Vote(votes []UsageVote) (usage *string, disputed bool) {
	precedence := [...]string{mobile, hosting, residential, business}
	best := len(precedence)
	for _, vote := range votes {
		rank := slices.Index(precedence[:], vote.Usage)
		if rank < 0 {
			continue
		}
		disputed = disputed || (best < len(precedence) && rank != best)
		best = min(best, rank)
	}
	if best == len(precedence) {
		return nil, false
	}
	return &precedence[best], disputed
}

// DeriveUsage classifies ipapi.is-shaped data. A nil result means usage is unknown.
func DeriveUsage(input any) *string {
	ipapi, _ := input.(map[string]any)
	if isMobile, _ := ipapi["is_mobile"].(bool); isMobile {
		usage := mobile
		return &usage
	}
	if isDatacenter, _ := ipapi["is_datacenter"].(bool); isDatacenter {
		usage := hosting
		return &usage
	}
	kind := objectType(ipapi["company"])
	if kind == "" {
		kind = objectType(ipapi["asn"])
	}

	var usage string
	switch kind {
	case "isp":
		usage = residential
	case "hosting":
		usage = hosting
	case "business", "education", "government", "banking":
		usage = business
	default:
		return nil
	}
	return &usage
}

func objectType(value any) string {
	object, _ := value.(map[string]any)
	kind, _ := object["type"].(string)
	// Python str.strip also treats the four ASCII information separators as whitespace.
	kind = strings.TrimFunc(kind, func(r rune) bool {
		return unicode.IsSpace(r) || (r >= '\x1c' && r <= '\x1f')
	})
	// Python lower expands this character to i plus a combining dot.
	return strings.ToLower(strings.ReplaceAll(kind, "İ", "i\u0307"))
}

// Merge returns a shallow copy of old with known fields from new overlaid.
// A nil field in new is copied only when the old record has no such field.
func Merge(old, new map[string]any) map[string]any {
	merged := make(map[string]any, len(old))
	maps.Copy(merged, old)
	for field, value := range new {
		if _, exists := merged[field]; value != nil || !exists {
			merged[field] = value
		}
	}
	return merged
}
