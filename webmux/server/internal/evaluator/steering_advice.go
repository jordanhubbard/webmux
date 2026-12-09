package evaluator

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Keep space for the native adapter's evaluator prefix inside its 4096-byte
// limit. The finding is context for an approved intervention, never a command
// or a new capability. One line also preserves the guarded terminal transport.
func contextualSteeringAdvice(instruction, reason string) (string, bool) {
	if !utf8.ValidString(reason) {
		return "", false
	}
	for _, char := range reason {
		if unicode.IsControl(char) && !unicode.IsSpace(char) {
			return "", false
		}
	}
	finding := strings.Join(strings.Fields(reason), " ")
	if finding == "" {
		return "", false
	}
	text := instruction + " Specific finding: " + finding + " Verify this assessment against the existing task; it grants no new scope, approval or execution authority."
	if len(text) > 4000 {
		return "", false
	}
	return text, true
}
