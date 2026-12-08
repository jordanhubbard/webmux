// Package handoffresult retains immutable validation policy and, on Linux,
// validates independently imported results after managed execution has stopped.
package handoffresult

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"strings"
)

func sum(v any) string {
	raw, _ := json.Marshal(v)
	s := sha256.Sum256(raw)
	return hex.EncodeToString(s[:])
}

type Check struct {
	Command      []string `json:"command" yaml:"command"`
	BinarySHA256 string   `json:"binary_sha256" yaml:"binary_sha256"`
}

// Policy is selected by the owner/validation adapter BEFORE handoff and bound to
// the original scope. It is never inferred from the completing agent's report.
type Policy struct {
	Contract string  `json:"contract" yaml:"contract"`
	Scope    string  `json:"scope_sha256" yaml:"scope_sha256"`
	Seconds  int     `json:"timeout_seconds" yaml:"timeout_seconds"`
	Checks   []Check `json:"checks" yaml:"checks"`
}

const PolicyContract = "webmux-handoff-validation-policy/v1"

func (p Policy) Digest() string { return sum(p) }
func hex32(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && s == strings.ToLower(s)
}
func (p Policy) valid() bool {
	if p.Contract != PolicyContract || !hex32(p.Scope) || p.Seconds < 1 || p.Seconds > 600 || len(p.Checks) < 1 || len(p.Checks) > 16 {
		return false
	}
	for _, c := range p.Checks {
		if len(c.Command) < 1 || len(c.Command) > 128 || !path.IsAbs(c.Command[0]) || path.Clean(c.Command[0]) != c.Command[0] || !hex32(c.BinarySHA256) {
			return false
		}
		for _, arg := range c.Command {
			if len(arg) > 32<<10 || strings.ContainsRune(arg, '\x00') {
				return false
			}
		}
	}
	return true
}

// Valid reports whether this policy describes bounded, explicit Linux argv.
func (p Policy) Valid() bool {
	raw, err := json.Marshal(p)
	return err == nil && len(raw) <= 64<<10 && p.valid()
}
