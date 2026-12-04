package httpapi

import (
	"encoding/json"
	"errors"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"time"
)

// This value remains comparable so every fresh-grant equality check also
// fences presentation mode, receiver/session allowlists, expiry and budgets.
// No existing session/terminal/connection grant is upgraded implicitly.
type presentationGrantPolicy struct {
	Mode      string          `json:"mode,omitempty" yaml:"mode,omitempty"`
	Windows   sessionGrantSet `json:"windows,omitempty" yaml:"windows,omitempty"`
	Sessions  sessionGrantSet `json:"sessions,omitempty" yaml:"sessions,omitempty"`
	ExpiresAt string          `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
	MaxViews  int             `json:"max_views,omitempty" yaml:"max_views,omitempty"`
	PerMinute int             `json:"per_minute,omitempty" yaml:"per_minute,omitempty"`
}

func validPresentationGrant(g serverGrant) bool {
	p := g.Presentation
	hasScope := g.Scopes.has("view.list") || g.Scopes.has("view.open")
	if !hasScope {
		return p == (presentationGrantPolicy{})
	}
	if p.Mode != "reviewed" && p.Mode != "automation" {
		return false
	}
	if !p.Windows.valid() || !p.Sessions.valid() || len(p.Windows.values()) == 0 || len(p.Sessions.values()) == 0 || !g.Runtimes.has(terminalRuntimeID) {
		return false
	}
	if p.MaxViews < 1 || p.MaxViews > 100 || p.PerMinute < 1 || p.PerMinute > 60 {
		return false
	}
	expiry, err := time.Parse(time.RFC3339, p.ExpiresAt)
	if err != nil {
		return false
	}
	outer, err := time.Parse(time.RFC3339, g.ExpiresAt)
	return err == nil && !expiry.After(outer)
}

func presentationPolicyActive(g serverGrant, now time.Time) bool {
	if !validPresentationGrant(g) || !activeServerGrant(g, now) {
		return false
	}
	expiry, err := time.Parse(time.RFC3339, g.Presentation.ExpiresAt)
	return err == nil && expiry.After(now)
}

func (p *presentationGrantPolicy) UnmarshalJSON(raw []byte) error {
	fields, err := protocol.DecodeObject(raw, 8192, 6)
	if err != nil {
		return errors.New("invalid presentation grant policy")
	}
	if len(fields) != 0 && len(fields) != 6 {
		return errors.New("presentation policy requires explicit mode, allowlists, expiry and limits")
	}
	for name := range fields {
		switch name {
		case "mode", "windows", "sessions", "expires_at", "max_views", "per_minute":
		default:
			return errors.New("unknown presentation policy field")
		}
	}
	type plain presentationGrantPolicy
	var value plain
	if json.Unmarshal(raw, &value) != nil {
		return errors.New("invalid presentation policy value")
	}
	*p = presentationGrantPolicy(value)
	return nil
}
