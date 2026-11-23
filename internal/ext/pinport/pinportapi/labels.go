package pinportapi

import (
	"fmt"
	"unicode"
	"unicode/utf8"
)

func validateLabel(label string) error {
	if utf8.RuneCountInString(label) > 128 {
		return fmt.Errorf("label: must be at most 128 characters")
	}
	for _, r := range label {
		if unicode.IsControl(r) {
			return fmt.Errorf("label: must not contain control characters")
		}
	}
	return nil
}
