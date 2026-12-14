package httpapi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// undocumentedRoutes lists every registered route that is intentionally not in
// the discovery catalog yet. A new route fails TestCatalogCoversEveryRoute until
// it is documented in api_discovery.go or listed here. Remove an entry when the
// route gains documentation. Federation handoff routes are private peer protocols:
// they require pinned mutual node identity and a separate coordination-handoff grant,
// and are deliberately excluded from the account-bearer client catalog.
const undocumentedRoutes = `
POST /api/federation/coordination/handoff-receiver
POST /api/federation/coordination/handoff-steering
POST /api/federation/coordination/handoff-source
POST /api/federation/coordination/migration
DELETE /api/auth/users/{username}
DELETE /api/clients/{id}
DELETE /api/credentials/grants/{grant}
DELETE /api/credentials/secrets/{secret}
DELETE /api/credentials/selection
DELETE /api/hosts/{id}
DELETE /api/hosts/{id}/client
DELETE /api/keys/{id}
DELETE /api/rdp/sessions/{id}
DELETE /api/server-grants/{grant}
DELETE /api/servers/{server}
DELETE /api/session-checkpoints/{id}/{checkpoint}
DELETE /api/sessions/{id}
DELETE /api/sessions/{id}/auth-handoff
DELETE /api/sessions/{id}/browser
DELETE /api/sessions/{id}/browser/profiles
DELETE /api/vnc/sessions/{id}
GET /api/agents/config
GET /api/agents/sessions
GET /api/agents/{agentId}/sessions
GET /api/ai/status
GET /api/auth/me
GET /api/auth/users
GET /api/clients
GET /api/clients/connect
GET /api/config
GET /api/config/fonts/{index}
GET /api/config/layout
GET /api/coordination
GET /api/credentials
GET /api/credentials/peers/{server}/available
GET /api/discovered-nodes
GET /api/federation/mac/bridge
GET /api/federation/native-sessions
GET /api/federation/native-term/{id}
GET /api/federation/saved-connections
GET /api/federation/sessions
GET /api/federation/term/{id}
GET /api/hosts
GET /api/keys
GET /api/mac/bridge
GET /api/native-bridge
GET /api/native-bridge/servers
GET /api/native-bridge/servers/{server}/saved-connections
GET /api/native-bridge/servers/{server}/sessions
GET /api/native-bridge/servers/{server}/term/{id}
GET /api/presentation/views/{operation}/terminal
GET /api/rdp/sessions
GET /api/rdp/sessions/{id}
GET /api/rdp/ws/{id}
GET /api/saved-connections
GET /api/server-directory
GET /api/servers
GET /api/servers/{server}/mac/bridge
GET /api/servers/{server}/saved-connections
GET /api/servers/{server}/sessions
GET /api/servers/{server}/term/{id}
GET /api/session-coordination/policy
GET /api/session-external-attachments/{id}
GET /api/session-checkpoints/{id}
GET /api/session-recovery/{id}
GET /api/sessions/templates
GET /api/sessions/templates/{id}
GET /api/sessions/{id}/browser/profiles
GET /api/setup/macos
GET /api/term/{id}
GET /api/usb-forwardings
GET /api/vnc/sessions
GET /api/vnc/sessions/{id}
GET /api/vnc/ws/{id}
GET /session-access/v1
GET /session-access/v1/peers
GET /session-access/v1/peers/{peer}
GET /session-access/v1/peers/{peer}/runtimes/{runtime}/connections
GET /session-access/v1/peers/{peer}/runtimes/{runtime}/connections/{id}
GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/items
GET /session-access/v1/peers/{peer}/runtimes/{runtime}/creations/{request}
GET /session-access/v1/peers/{peer}/runtimes/{runtime}/operations/{request}
GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions
GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}
GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/terminal
GET /session-access/v1/runtimes/{runtime}/connections
GET /session-access/v1/runtimes/{runtime}/connections/{id}
GET /session-access/v1/runtimes/{runtime}/sessions/{id}/items
GET /session-access/v1/runtimes/{runtime}/creations/{request}
GET /session-access/v1/runtimes/{runtime}/operations/{request}
GET /session-access/v1/runtimes/{runtime}/sessions
GET /session-access/v1/runtimes/{runtime}/sessions/{id}
GET /session-access/v1/runtimes/{runtime}/sessions/{id}/terminal
GET /session-access/v1/runtimes/{runtime}/windows
PATCH /api/rdp/sessions/{id}
PATCH /api/session-checkpoints/{id}/{checkpoint}
PATCH /api/session-recovery/{id}
PATCH /api/sessions/{id}
PATCH /api/vnc/sessions/{id}
POST /api/agents/{agentId}/attach
POST /api/agents/{agentId}/scratch
POST /api/ai/chat
POST /api/auth/bootstrap
POST /api/auth/login
POST /api/auth/refresh
POST /api/auth/register
POST /api/auth/ticket
POST /api/clients/enroll
POST /api/clients/pair-code
POST /api/clients/{id}/refresh
POST /api/coordination/attach
POST /api/credentials/grants
POST /api/credentials/secrets
POST /api/credentials/setup
POST /api/federation/coordination/messages
POST /api/federation/coordination/owner-messages
POST /api/federation/coordination/reservations
POST /api/federation/coordination/snapshot
POST /api/federation/coordination/work
POST /api/federation/credentials
POST /api/federation/node-identity
POST /api/federation/saved-sessions
POST /api/federation/sessions
POST /api/federation/sessions/{id}/{action}
POST /api/hosts
POST /api/hosts/{id}/client
POST /api/keys
POST /api/native-bridge/servers/{server}/saved-sessions
POST /api/presentation/windows
POST /api/presentation/windows/{window}/actions
POST /api/presentation/windows/{window}/close
POST /api/presentation/windows/{window}/poll
POST /api/rdp/sessions
POST /api/rdp/sessions/{id}/reconnect
POST /api/servers/{server}/sessions
POST /api/servers/{server}/sessions/{id}/{action}
POST /api/servers/{server}/verify-identity
POST /api/session-checkpoints/{id}
POST /api/session-checkpoints/{id}/{checkpoint}/restore
POST /api/session-recovery/{id}
POST /api/sessions
POST /api/sessions/{id}/auth-handoff
POST /api/sessions/{id}/browser
POST /api/sessions/{id}/browser/profiles
POST /api/sessions/{id}/files
POST /api/sessions/{id}/local-stop
POST /api/sessions/{id}/reconnect
POST /api/setup/macos
POST /api/upload
POST /api/usb-forwardings
POST /api/usb-forwardings/{id}/claim
POST /api/usb-forwardings/{id}/report
POST /api/usb-forwardings/{id}/stop
POST /api/vnc/sessions
POST /api/vnc/sessions/{id}/reconnect
POST /session-access/v1/peers/{peer}/runtimes/{runtime}/connections/{id}/open
POST /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions
POST /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/messages
POST /session-access/v1/runtimes/{runtime}/connections/{id}/open
POST /session-access/v1/runtimes/{runtime}/sessions
POST /session-access/v1/runtimes/{runtime}/sessions/{id}/messages
POST /session-access/v1/runtimes/{runtime}/windows/{window}/views
PUT /api/config
PUT /api/config/layout
PUT /api/credentials/secrets/{secret}
PUT /api/credentials/selection
PUT /api/hosts/{id}
PUT /api/server-grants/{grant}
PUT /api/servers/{server}
PUT /api/session-coordination/policy
`

// optionalRoutes exist only in some configurations (static UI fallback).
var optionalRoutes = map[string]bool{"GET /": true}

func TestCatalogCoversEveryRoute(t *testing.T) {
	s, _ := fixture(t, "none")
	registered := map[string]bool{}
	for _, p := range s.routes().patterns {
		registered[p] = true
	}
	documented := map[string]bool{}
	for _, op := range catalogOperations {
		if documented[op.Route()] {
			t.Errorf("duplicate catalog operation %s", op.Route())
		}
		documented[op.Route()] = true
		if !registered[op.Route()] {
			t.Errorf("catalog lists %s but no such route is registered", op.Route())
		}
	}
	allowed := map[string]bool{}
	for _, r := range strings.Split(strings.TrimSpace(undocumentedRoutes), "\n") {
		if allowed[r] {
			t.Errorf("duplicate undocumented entry %s", r)
		}
		allowed[r] = true
		if documented[r] {
			t.Errorf("%s is both documented and allowlisted", r)
		}
		if !registered[r] {
			t.Errorf("undocumented allowlist has %s but no such route is registered", r)
		}
	}
	var missing []string
	for r := range registered {
		if !documented[r] && !allowed[r] && !optionalRoutes[r] {
			missing = append(missing, r)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("routes neither documented nor allowlisted (add to catalogOperations or undocumentedRoutes):\n%s", strings.Join(missing, "\n"))
	}
}

// validate checks a decoded JSON value against the subset of JSON Schema the
// catalog uses: type (string or list), enum, required, properties, items.
// Undeclared properties are allowed.
func validate(path string, s schema, v any) error {
	if t, ok := s["type"]; ok {
		var types []string
		switch x := t.(type) {
		case string:
			types = []string{x}
		case []string:
			types = x
		}
		match := false
		for _, want := range types {
			switch want {
			case "null":
				match = match || v == nil
			case "string":
				_, ok := v.(string)
				match = match || ok
			case "boolean":
				_, ok := v.(bool)
				match = match || ok
			case "number":
				_, ok := v.(float64)
				match = match || ok
			case "integer":
				f, ok := v.(float64)
				match = match || (ok && f == float64(int64(f)))
			case "object":
				_, ok := v.(map[string]any)
				match = match || ok
			case "array":
				_, ok := v.([]any)
				match = match || ok
			}
		}
		if !match {
			return fmt.Errorf("%s: %T %v is not %v", path, v, v, types)
		}
	}
	if enum, ok := s["enum"].([]string); ok {
		found := false
		for _, e := range enum {
			found = found || v == e
		}
		if !found {
			return fmt.Errorf("%s: %v not in %v", path, v, enum)
		}
	}
	if m, ok := v.(map[string]any); ok {
		if req, ok := s["required"].([]string); ok {
			for _, k := range req {
				if _, ok := m[k]; !ok {
					return fmt.Errorf("%s: missing required %q", path, k)
				}
			}
		}
		if props, ok := s["properties"].(map[string]any); ok {
			for k, sub := range props {
				if val, ok := m[k]; ok {
					if err := validate(path+"."+k, sub.(schema), val); err != nil {
						return err
					}
				}
			}
		}
	}
	if a, ok := v.([]any); ok {
		if items, ok := s["items"].(schema); ok {
			for i, e := range a {
				if err := validate(fmt.Sprintf("%s[%d]", path, i), items, e); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func TestValidatorRejectsMismatch(t *testing.T) {
	sc := obj(map[string]any{"a": typ("string"), "n": schema{"type": []string{"integer", "null"}}}, "a")
	for _, bad := range []string{`{}`, `{"a":1}`, `{"a":"x","n":1.5}`, `[]`} {
		var v any
		_ = json.Unmarshal([]byte(bad), &v)
		if validate("$", sc, v) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	var v any
	_ = json.Unmarshal([]byte(`{"a":"x","n":null,"extra":1}`), &v)
	if err := validate("$", sc, v); err != nil {
		t.Error(err)
	}
}

func opSchema(t *testing.T, route string, status int) schema {
	t.Helper()
	for _, op := range catalogOperations {
		if op.Route() == route {
			for _, r := range op.Responses {
				if r.Status == status {
					return r.Schema
				}
			}
		}
	}
	t.Fatalf("no schema for %s %d", route, status)
	return nil
}

func validateBody(t *testing.T, route string, status int, body []byte) {
	t.Helper()
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%s: %v: %s", route, err, body)
	}
	if err := validate(route, opSchema(t, route, status), v); err != nil {
		t.Errorf("%v\n%s", err, body)
	}
}

func TestDocumentedResponsesMatchCatalog(t *testing.T) {
	_, handler := fixture(t, "local")
	check := func(route string, status int, path, token string) {
		t.Helper()
		w := request(handler, "GET", path, "", token)
		requireStatus(t, w, status)
		validateBody(t, route, status, w.Body.Bytes())
	}
	check("GET /api/health", 200, "/api/health", "")
	check("GET /api/auth/status", 200, "/api/auth/status", "")
	check("GET /api/openapi.json", 200, "/api/openapi.json", "")
	check("GET /api/help", 200, "/api/help", "")
	check("GET /api/sessions", 401, "/api/sessions", "")
	check("GET /api/events", 401, "/api/events", "")
	token := responseToken(t, request(handler, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	check("GET /api/server-info", 200, "/api/server-info", token)
	check("GET /api/sessions", 200, "/api/sessions", token)
	check("GET /api/sessions/{id}", 404, "/api/sessions/nope", token)
}

func TestDiscoveryEndpoints(t *testing.T) {
	_, handler := fixture(t, "local")
	for path, mime := range map[string]string{"/api/openapi.json": "application/json", "/api/help": "application/json", "/llms.txt": "text/markdown"} {
		w := request(handler, "GET", path, "", "") // unauthenticated
		requireStatus(t, w, 200)
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, mime) {
			t.Errorf("%s content type %q", path, ct)
		}
	}
	var doc struct {
		OpenAPI string                    `json:"openapi"`
		Paths   map[string]map[string]any `json:"paths"`
	}
	openapi := request(handler, "GET", "/api/openapi.json", "", "").Body.String()
	if err := json.Unmarshal([]byte(openapi), &doc); err != nil || !strings.HasPrefix(doc.OpenAPI, "3.1") {
		t.Fatalf("openapi: %v %q", err, doc.OpenAPI)
	}
	help := request(handler, "GET", "/api/help", "", "").Body.String()
	llms := request(handler, "GET", "/llms.txt", "", "").Body.String()
	for _, op := range catalogOperations {
		if doc.Paths[op.Path][strings.ToLower(op.Method)] == nil {
			t.Errorf("openapi lacks %s", op.Route())
		}
		if !strings.Contains(llms, "`"+op.Route()+"`") {
			t.Errorf("llms.txt lacks %s", op.Route())
		}
		if !strings.Contains(help, `"`+op.ID+`"`) {
			t.Errorf("help lacks %s", op.ID)
		}
	}
	// Unsupported methods keep failing explicitly.
	requireStatus(t, request(handler, "POST", "/llms.txt", "", ""), 405)
	requireStatus(t, request(handler, "PUT", "/api/help", "", ""), 405)
	// Static output: no configuration, host or path data.
	for _, bad := range []string{"fixture", "/home/", "/tmp/", "owner-password", "jwt_secret"} {
		if strings.Contains(openapi+help+llms, bad) {
			t.Errorf("discovery output contains %q", bad)
		}
	}
}

func TestDiscoveryNotShadowedByStaticFallback(t *testing.T) {
	s, _ := fixture(t, "none")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>SPA</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.webDir = dir
	handler := s.Handler()
	for _, path := range []string{"/llms.txt", "/api/help", "/api/openapi.json"} {
		w := request(handler, "GET", path, "", "")
		requireStatus(t, w, 200)
		if strings.Contains(w.Body.String(), "SPA") {
			t.Errorf("%s served the SPA", path)
		}
	}
}
