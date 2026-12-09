package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

const sessionClientGrantKind = "session-client"

type sessionClientRouteKey struct{}

// A canonical value set keeps serverGrant comparable: existing fresh-authority
// checks must include scopes and audiences rather than alias a mutable slice.
type sessionGrantSet string

var sessionGrantValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,191}$`)

func (s *sessionGrantSet) assign(values []string) error {
	if len(values) > 32 {
		return errors.New("session grant set exceeds its limit")
	}
	copyValues := append([]string(nil), values...)
	sort.Strings(copyValues)
	for i, value := range copyValues {
		if !sessionGrantValue.MatchString(value) || i > 0 && copyValues[i-1] == value {
			return errors.New("session grant set requires unique bounded identifiers")
		}
	}
	*s = sessionGrantSet(strings.Join(copyValues, "\n"))
	return nil
}
func (s sessionGrantSet) values() []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(string(s), "\n")
}
func (s sessionGrantSet) has(value string) bool {
	values := s.values()
	i := sort.SearchStrings(values, value)
	return i < len(values) && values[i] == value
}
func (s sessionGrantSet) valid() bool {
	var canonical sessionGrantSet
	return canonical.assign(s.values()) == nil && canonical == s
}
func (s sessionGrantSet) MarshalJSON() ([]byte, error) { return json.Marshal(s.values()) }
func (s *sessionGrantSet) UnmarshalJSON(raw []byte) error {
	if len(raw) > 8192 || strings.TrimSpace(string(raw)) == "null" {
		return errors.New("session grant set requires an array")
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	return s.assign(values)
}
func (s sessionGrantSet) MarshalYAML() (any, error) { return s.values(), nil }
func (s *sessionGrantSet) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		return errors.New("session grant set requires an array")
	}
	var values []string
	if err := node.Decode(&values); err != nil {
		return err
	}
	return s.assign(values)
}
func validSessionGrantScopes(g serverGrant) bool {
	if !g.Scopes.valid() || !g.Runtimes.valid() {
		return false
	}
	for _, scope := range g.Scopes.values() {
		switch scope {
		case "fleet.read", "session.read", "session.create", "session.items", "session.message", "session.respond", "session.steer", "session.interrupt",
			"terminal.observe", "terminal.input", "connection.list", "connection.open", "operation.read", "view.list", "view.open":
		default:
			return false
		}
	}
	if len(g.Runtimes.values()) > 16 {
		return false
	}
	for _, runtime := range g.Runtimes.values() {
		if runtime == "all" || runtime == "local" {
			return false
		}
	}
	return (g.Scopes == "") == (g.Runtimes == "") && validPresentationGrant(g)
}

// Only this fixed session router can mark a client credential's purpose.
// Fresh-current checks include every capability, audience and credential epoch.
func (s *Server) sessionAccessCurrent(r *http.Request, expected serverGrant) bool {
	current, valid := s.federationGrant(r)
	return valid && current == expected && s.federationAdmin(current.Owner) &&
		(serverGrantKind(current) == "server" || serverGrantKind(current) == sessionClientGrantKind)
}
func (s *Server) sessionAccessInbound(next authenticatedHandler, scope string, runtime bool) http.Handler {
	inner := s.federationInbound(func(w http.ResponseWriter, r *http.Request, owner string) {
		grant, _ := r.Context().Value(federationContextKey{}).(serverGrant)
		kind := serverGrantKind(grant)
		allowedScope := false
		for _, candidate := range strings.Split(scope, "|") {
			if grant.Scopes.has(candidate) {
				allowedScope = true
			}
		}
		if (kind != "server" && kind != sessionClientGrantKind) || !allowedScope ||
			runtime && !grant.Runtimes.has(r.PathValue("runtime")) {
			writeError(w, 403, "Session capability or runtime audience is not granted")
			return
		}
		if !s.federationAccess(w, owner) {
			return
		}
		if !s.sessionAccessCurrent(r, grant) {
			writeError(w, 403, "Session authority changed")
			return
		}
		if !strings.HasSuffix(r.Pattern, "/terminal") {
			reserve := s.reserveNativeSessionRequest
			if strings.HasSuffix(r.Pattern, "/activity") {
				if cursor, valid := nativeSessionQuery(r); valid && cursor != "" {
					reserve = s.reserveNativeActivityRequest
				}
			}
			release, ok := reserve(grant.ID)
			if !ok {
				writeError(w, 503, "session_capacity")
				return
			}
			defer release()
		}
		w.Header().Set("Cache-Control", "no-store")
		// Match the existing receiving-account binding used by native WebMux
		// clients. This header names the authenticated controller account, not a
		// downstream runtime owner and not caller-provided metadata.
		w.Header().Set("X-WebMux-Native-Account", base64.RawURLEncoding.EncodeToString([]byte(owner)))
		next(w, r, owner)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionClientRouteKey{}, true)))
	})
}
