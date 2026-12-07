package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// Complete native catalogs require multiple individually bounded daemon reads.
// Catalog forwarding allows transport overhead; status and mutations keep their
// existing budgets. Callers' earlier cancellation/deadlines always win.
const commonCatalogReadTimeout = 20 * time.Second
const commonCatalogForwardTimeout = 25 * time.Second

func commonRequestTimeout(method, path string) time.Duration {
	parts := strings.Split(path, "/")
	if method == http.MethodGet && len(parts) == 6 && parts[0] == "" &&
		parts[1] == "session-access" && parts[2] == "v1" && parts[3] == "runtimes" &&
		protocol.ValidOpaqueID(parts[4]) && (parts[5] == "sessions" || parts[5] == "connections" || parts[5] == "activity") {
		return commonCatalogForwardTimeout
	}
	return 10 * time.Second
}

// Profiles are local operator configuration, never a caller-selected origin,
// credential, actor or arbitrary proxy route. Native runtimes remain standalone.
type sessionRuntimeProfile struct {
	RuntimeID       string             `yaml:"runtime_id"`
	WebMuxOwner     string             `yaml:"webmux_owner"`
	URL             string             `yaml:"url"`
	AllowHTTP       bool               `yaml:"allow_http"`
	TokenEnv        string             `yaml:"token_env,omitempty"`
	Credential      string             `yaml:"credential,omitempty"`
	AuthorityID     string             `yaml:"authority_id"`
	HostID          string             `yaml:"host_id"`
	NativeOwner     protocol.Principal `yaml:"native_owner"`
	NativePrincipal protocol.Principal `yaml:"native_principal"`
}
type sessionRuntimeProfiles struct {
	Version   int                     `yaml:"version"`
	Providers []sessionRuntimeProfile `yaml:"providers"`
}

func validRuntimeOrigin(raw string, allowHTTP bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "http" && allowHTTP && ip != nil && ip.IsLoopback()
}
func (s *Server) sessionRuntimeProfiles() (sessionRuntimeProfiles, error) {
	var config sessionRuntimeProfiles
	err := s.store.ReadConfig("session-access.yaml", &config)
	if errors.Is(err, os.ErrNotExist) {
		return sessionRuntimeProfiles{Version: 1}, nil
	}
	if err != nil || config.Version != 1 || len(config.Providers) > 16 {
		return config, errors.New("provider_configuration_unavailable")
	}
	seen := map[string]bool{}
	for _, p := range config.Providers {
		key := p.WebMuxOwner + "\x00" + p.RuntimeID
		if !protocol.ValidOpaqueID(p.RuntimeID) || p.RuntimeID == terminalRuntimeID || p.RuntimeID == "codex" ||
			p.RuntimeID == "all" || p.RuntimeID == "local" || p.WebMuxOwner == "" || len(p.WebMuxOwner) > 256 ||
			seen[key] || !validRuntimeOrigin(p.URL, p.AllowHTTP) || !validServerCredential(p.TokenEnv, p.Credential) ||
			!protocol.ValidOpaqueID(p.AuthorityID) || !protocol.ValidOpaqueID(p.HostID) || !p.NativeOwner.Valid() ||
			!p.NativePrincipal.Valid() || p.NativeOwner.AuthorityID != p.AuthorityID || p.NativePrincipal.AuthorityID != p.AuthorityID {
			return config, errors.New("provider_configuration_unavailable")
		}
		seen[key] = true
	}
	return config, nil
}
func (s *Server) runtimeProfile(owner, id string) (sessionRuntimeProfile, string, error) {
	config, err := s.sessionRuntimeProfiles()
	if err != nil {
		return sessionRuntimeProfile{}, "", err
	}
	for _, p := range config.Providers {
		if p.RuntimeID == id && p.WebMuxOwner == owner {
			token := serverCredential(p.TokenEnv, p.Credential)
			if !validSavedCredential(token) {
				return p, "", errors.New("provider_credential_unavailable")
			}
			return p, token, nil
		}
	}
	return sessionRuntimeProfile{}, "", errors.New("runtime_not_found")
}
func (s *Server) runtimeProfileCurrent(p sessionRuntimeProfile, token string) bool {
	current, key, err := s.runtimeProfile(p.WebMuxOwner, p.RuntimeID)
	return err == nil && current == p && key == token
}
func commonCapabilities(native []string, g serverGrant) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, cap := range native {
		scope := ""
		switch cap {
		case "session.list", "session.status", "session.activity":
			scope = "session.read"
		case "session.message":
			scope = "session.message"
		}
		if scope != "" && g.Scopes.has(scope) && !seen[cap] {
			seen[cap] = true
			result = append(result, cap)
		}
	}
	return result
}
func containsCapability(values []string, cap string) bool {
	for _, v := range values {
		if v == cap {
			return true
		}
	}
	return false
}
func (s *Server) runtimeHTTPRequest(ctx context.Context, p sessionRuntimeProfile, token, method, path, cursor string, body []byte) (int, []byte, error) {
	headers := http.Header{"Authorization": {"Bearer " + token}}
	return s.commonFixedRequest(ctx, p.URL, headers, nil, method, path, cursor, body)
}
func (s *Server) runtimeHTTPRequestQuery(ctx context.Context, p sessionRuntimeProfile, token, method, path, query string, body []byte) (int, []byte, error) {
	if query != "" && query != "kind=connection.open" {
		return 0, nil, errors.New("invalid_operation_query")
	}
	return s.commonFixedRequestQuery(ctx, p.URL, http.Header{"Authorization": {"Bearer " + token}}, nil, method, path, query, body)
}
func (s *Server) commonFixedRequest(ctx context.Context, origin string, headers http.Header, transport *http.Transport, method, path, cursor string, body []byte) (int, []byte, error) {
	query := ""
	if cursor != "" {
		query = url.Values{"cursor": {cursor}}.Encode()
	}
	return s.commonFixedRequestQuery(ctx, origin, headers, transport, method, path, query, body)
}
func (s *Server) commonFixedRequestQuery(ctx context.Context, origin string, headers http.Header, transport *http.Transport, method, path, query string, body []byte) (int, []byte, error) {
	target, err := url.Parse(origin)
	if err != nil {
		return 0, nil, errors.New("provider_unavailable")
	}
	decodedPath, err := url.PathUnescape(path)
	if err != nil || !strings.HasPrefix(decodedPath, "/") {
		return 0, nil, errors.New("invalid_operation_path")
	}
	target.Path = decodedPath
	target.RawPath = path
	target.RawQuery = query
	target.Fragment = ""
	ctx, cancel := context.WithTimeout(ctx, commonRequestTimeout(method, decodedPath))
	defer cancel()
	var requestBody io.Reader
	if body != nil {
		requestBody = io.NopCloser(bytes.NewReader(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), requestBody)
	if err != nil {
		return 0, nil, errors.New("provider_unavailable")
	}
	req.Header = headers.Clone()
	if ctx.Value(catalogCoverageContextKey{}) == true && method == "GET" && strings.HasSuffix(decodedPath, "/sessions") {
		req.Header.Set(catalogCoverageHeader, "v1")
	}

	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if transport == nil {
		transport = http.DefaultTransport.(*http.Transport).Clone()
	}
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	if body != nil {
		transport.DisableKeepAlives = true
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return 0, nil, errors.New("provider_transport_uncertain")
	}
	defer response.Body.Close()
	contentType, _, parseErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode >= 200 && response.StatusCode < 300 && (parseErr != nil || contentType != "application/json") {
		return response.StatusCode, nil, errors.New("provider_contract_unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 512*1024+1))
	if err != nil || len(raw) > 512*1024 || !utf8.Valid(raw) {
		return response.StatusCode, nil, errors.New("provider_response_unavailable")
	}
	if response.StatusCode == 429 {
		seconds, _ := strconv.Atoi(response.Header.Get("Retry-After"))
		if seconds < 1 || seconds > 900 {
			seconds = 0
		}
		return response.StatusCode, raw, &commonReviewRateLimit{RetryAfterSeconds: seconds}
	}
	return response.StatusCode, raw, nil
}
func (s *Server) runtimeHTTPDescribe(r *http.Request, p sessionRuntimeProfile, token string, g serverGrant) (commonRuntime, error) {
	code, raw, err := s.runtimeHTTPRequest(r.Context(), p, token, "GET", "/session-access/v1", "", nil)
	if err != nil || code != 200 {
		return commonRuntime{}, errors.New("provider_unavailable")
	}
	var description struct {
		Contract  string             `json:"contract"`
		Runtimes  []commonRuntime    `json:"runtimes"`
		Principal protocol.Principal `json:"authenticated_principal"`
	}
	if json.Unmarshal(raw, &description) != nil || description.Contract != protocol.Contract ||
		description.Principal != p.NativePrincipal || len(description.Runtimes) > 32 {
		return commonRuntime{}, errors.New("provider_identity_changed")
	}
	var found *commonRuntime
	for _, runtime := range description.Runtimes {
		if runtime.RuntimeID != p.RuntimeID {
			continue
		}
		if found != nil || runtime.AuthorityID != p.AuthorityID || runtime.HostID != p.HostID || runtime.Owner != p.NativeOwner ||
			!protocol.ValidOpaqueID(runtime.RuntimeIncarnation) || len(runtime.Capabilities) > 16 ||
			len(runtime.DisplayName) > 512 || len(runtime.Kind) > 128 {
			return commonRuntime{}, errors.New("provider_identity_changed")
		}
		value := runtime
		found = &value
	}
	if found == nil || !s.runtimeProfileCurrent(p, token) {
		return commonRuntime{}, errors.New("provider_identity_changed")
	}
	if found.AuthenticatedPrincipal != nil && *found.AuthenticatedPrincipal != p.NativePrincipal {
		return commonRuntime{}, errors.New("provider_identity_changed")
	}
	principal := p.NativePrincipal
	found.AuthenticatedPrincipal = &principal
	found.Capabilities = commonConnectionCapabilities(commonCapabilities(found.Capabilities, g), found.Capabilities, g)
	return *found, nil
}
func commonHTTPRow(row *commonSession, runtime commonRuntime, g serverGrant) bool {
	v := row.Selection
	if v.Validate() != nil || row.ID != v.SessionID || v.AuthorityID != runtime.AuthorityID ||
		v.HostID != runtime.HostID || v.RuntimeID != runtime.RuntimeID || v.RuntimeIncarnation != runtime.RuntimeIncarnation ||
		v.Owner.AuthorityID != runtime.AuthorityID || v.ExpiresAtMS <= time.Now().UnixMilli() ||
		len(row.DisplayName) > 512 || row.Kind == "" || len(row.Kind) > 128 || len(row.NativeStatus) > 128 || len(row.Capabilities) > 16 ||
		row.NativeMachineID != "" && !protocol.ValidOpaqueID(row.NativeMachineID) || len(row.LastHeartbeatAt) > 128 {
		return false
	}
	row.Capabilities = commonCapabilities(row.Capabilities, g)
	// Catalog access is not a direct execution-host probe.
	row.Reachability = "unknown"
	return true
}
func (s *Server) nativeOperationID(p sessionRuntimeProfile, grant serverGrant, requestID string) (string, error) {
	origin, err := discovery.LoadNodePolicy(s.store)
	if err != nil {
		return "", errors.New("origin_identity_unavailable")
	}
	raw, _ := json.Marshal([]string{origin.ID, p.AuthorityID, p.HostID, p.RuntimeID, p.WebMuxOwner, grant.Owner, grant.ID, requestID})
	sum := sha256.Sum256(raw)
	return "delegated:" + hex.EncodeToString(sum[:]), nil
}
func runtimeBasePath(id string) string { return "/session-access/v1/runtimes/" + url.PathEscape(id) }
func (s *Server) commonHTTPRead(w http.ResponseWriter, r *http.Request, owner string, status bool) {
	r = withCatalogCoverage(r)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	p, token, err := s.runtimeProfile(owner, r.PathValue("runtime"))
	if err != nil {
		writeError(w, 503, "provider_not_configured_or_unavailable")
		return
	}
	cursor, ok := nativeSessionQuery(r)
	if !ok || status && r.URL.RawQuery != "" || status && !protocol.ValidOpaqueID(r.PathValue("id")) {
		writeError(w, 400, "invalid_session_query")
		return
	}
	runtime, err := s.runtimeHTTPDescribe(r, p, token, g)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	cap := "session.list"
	path := runtimeBasePath(p.RuntimeID) + "/sessions"
	if status {
		cap = "session.status"
		path += "/" + url.PathEscape(r.PathValue("id"))
	}
	if !containsCapability(runtime.Capabilities, cap) {
		writeError(w, 501, "operation_unsupported")
		return
	}
	code, raw, err := s.runtimeHTTPRequest(r.Context(), p, token, "GET", path, cursor, nil)
	if err != nil || code != 200 {
		if code == 404 || code == 409 || code == 401 || code == 403 {
			writeError(w, code, "provider_rejected")
			return
		}
		writeError(w, 502, "provider_unavailable")
		return
	}
	var result any
	if status {
		var body struct {
			Contract     string        `json:"contract"`
			Session      commonSession `json:"session"`
			ObservedAtMS int64         `json:"observed_at_ms"`
		}
		if json.Unmarshal(raw, &body) != nil || body.Contract != protocol.Contract || body.Session.ID != r.PathValue("id") ||
			!commonHTTPRow(&body.Session, runtime, g) {
			writeError(w, 502, "provider_contract_unavailable")
			return
		}
		result = body
	} else {
		var body struct {
			Contract     string           `json:"contract"`
			Sessions     []commonSession  `json:"sessions"`
			Coverage     *catalogCoverage `json:"coverage,omitempty"`
			NextCursor   *string          `json:"next_cursor"`
			ObservedAtMS int64            `json:"observed_at_ms"`
		}
		if json.Unmarshal(raw, &body) != nil || body.Contract != protocol.Contract || body.Sessions == nil ||
			!catalogCoverageAllowed(r, body.Coverage) || len(body.Sessions) > 100 || body.NextCursor != nil && len(*body.NextCursor) > 512 {
			writeError(w, 502, "provider_contract_unavailable")
			return
		}
		seen := map[string]bool{}
		for i := range body.Sessions {
			row := &body.Sessions[i]
			if seen[row.ID] || !commonHTTPRow(row, runtime, g) {
				writeError(w, 502, "provider_contract_unavailable")
				return
			}
			seen[row.ID] = true
		}
		result = body
	}
	if !s.runtimeProfileCurrent(p, token) || !s.sessionAccessCurrent(r, g) {
		writeError(w, 409, "session_authority_changed")
		return
	}
	writeJSON(w, 200, result)
}
func (s *Server) commonHTTPMessage(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") == terminalRuntimeID {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if !protocol.ValidOpaqueID(r.PathValue("id")) || r.URL.RawQuery != "" {
		writeError(w, 400, "invalid_operation")
		return
	}
	// Bound time and bytes before looking up or dispatching any native operation.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxMessageOperationBytes))
	if err != nil {
		writeError(w, 413, "operation_body_unavailable_or_too_large")
		return
	}
	operation, err := protocol.DecodeMessageOperation(raw)
	if err != nil || operation.Selection.SessionID != r.PathValue("id") || operation.Selection.RuntimeID != r.PathValue("runtime") {
		writeError(w, 400, "invalid_operation")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	if r.PathValue("runtime") == codexRuntimeID {
		s.commonCodexMessage(w, r, owner, operation, g)
		return
	}
	p, token, err := s.runtimeProfile(owner, r.PathValue("runtime"))
	if err != nil {
		writeError(w, 503, "provider_not_configured_or_unavailable")
		return
	}
	runtime, err := s.runtimeHTTPDescribe(r, p, token, g)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	if !containsCapability(runtime.Capabilities, "session.message") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	selected := operation.Selection
	if selected.AuthorityID != runtime.AuthorityID || selected.HostID != runtime.HostID ||
		selected.RuntimeIncarnation != runtime.RuntimeIncarnation || selected.Owner.AuthorityID != runtime.AuthorityID ||
		selected.ExpiresAtMS <= time.Now().UnixMilli() {
		writeError(w, 409, "selection_changed_or_expired")
		return
	}
	requestID := operation.RequestID
	operation.RequestID, err = s.nativeOperationID(p, g, requestID)
	if err != nil {
		writeError(w, 503, "origin_identity_unavailable")
		return
	}
	encoded, _ := json.Marshal(operation)
	if !s.runtimeProfileCurrent(p, token) || !s.sessionAccessCurrent(r, g) {
		writeError(w, 409, "session_authority_changed")
		return
	}
	code, response, err := s.runtimeHTTPRequest(r.Context(), p, token, "POST", runtimeBasePath(p.RuntimeID)+"/sessions/"+url.PathEscape(selected.SessionID)+"/messages", "", encoded)
	if err == nil && (code == 400 || code == 401 || code == 403 || code == 404 || code == 409 || code == 413 || code == 428 || code == 501) {
		writeError(w, code, "provider_rejected")
		return
	}
	if err != nil || code != 202 || !s.runtimeProfileCurrent(p, token) || !s.sessionAccessCurrent(r, g) {
		writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "receipt": map[string]any{"request_id": requestID, "disposition": "uncertain", "replayed": false, "context": map[string]any{"selection": selected}}})
		return
	}
	if !writeCommonReceipt(w, response, requestID, operation.RequestID, 202, &selected, p) {
		writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "receipt": map[string]any{"request_id": requestID, "disposition": "uncertain", "replayed": false, "context": map[string]any{"selection": selected}}})
	}
}
func writeCommonReceipt(w http.ResponseWriter, raw []byte, requestID, nativeID string, status int, expected *protocol.Selection, p sessionRuntimeProfile) bool {
	var body struct {
		Contract string                     `json:"contract"`
		Receipt  map[string]json.RawMessage `json:"receipt"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Contract != protocol.Contract || body.Receipt == nil {
		return false
	}
	var id, disposition string
	if json.Unmarshal(body.Receipt["request_id"], &id) != nil || id != nativeID ||
		json.Unmarshal(body.Receipt["disposition"], &disposition) != nil || (disposition != "admitted" && disposition != "uncertain") {
		return false
	}
	var context map[string]json.RawMessage
	if json.Unmarshal(body.Receipt["context"], &context) != nil {
		return false
	}
	selected, err := protocol.DecodeSelection(context["selection"])
	if err != nil || selected.AuthorityID != p.AuthorityID || selected.HostID != p.HostID ||
		selected.RuntimeID != p.RuntimeID || selected.Owner.AuthorityID != p.AuthorityID ||
		expected != nil && selected != *expected {
		return false
	}
	projected := map[string]any{"request_id": requestID, "disposition": disposition, "context": map[string]any{"selection": selected}}
	if rawID := body.Receipt["id"]; rawID != nil {
		var receiptID string
		if json.Unmarshal(rawID, &receiptID) != nil || !protocol.ValidOpaqueID(receiptID) {
			return false
		}
		projected["id"] = receiptID
	}
	if rawReplay := body.Receipt["replayed"]; rawReplay != nil {
		var replayed bool
		if json.Unmarshal(rawReplay, &replayed) != nil || bytes.Equal(bytes.TrimSpace(rawReplay), []byte("null")) {
			return false
		}
		projected["replayed"] = replayed
	}
	if observation := body.Receipt["native_observation"]; observation != nil {
		var value codexMessageObservation
		if len(observation) <= 1024 && json.Unmarshal(observation, &value) == nil && value.valid() {
			projected["native_observation"] = value
		}
		// Optional later observations cannot demote a verified admission receipt.
	}
	writeJSON(w, status, map[string]any{"contract": protocol.Contract, "receipt": projected})
	return true
}
func (s *Server) commonHTTPReceipt(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery == "kind=view.open" {
		s.commonPresentationReceipt(w, r, owner)
		return
	}
	kind, valid := connectionOperationKind(r)
	if !valid {
		writeError(w, 400, "invalid_operation_query")
		return
	}
	if kind == "connection.open" {
		s.commonHTTPConnectionReceipt(w, r, owner)
		return
	}

	if r.PathValue("runtime") == terminalRuntimeID {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if !protocol.ValidOpaqueID(r.PathValue("request")) || r.URL.RawQuery != "" {
		writeError(w, 400, "invalid_operation")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	if r.PathValue("runtime") == codexRuntimeID {
		s.commonCodexMessageReceipt(w, r, owner, g)
		return
	}
	p, token, err := s.runtimeProfile(owner, r.PathValue("runtime"))
	if err != nil {
		writeError(w, 503, "provider_not_configured_or_unavailable")
		return
	}
	if _, err = s.runtimeHTTPDescribe(r, p, token, g); err != nil {
		writeError(w, 502, err.Error())
		return
	}
	nativeID, err := s.nativeOperationID(p, g, r.PathValue("request"))
	if err != nil {
		writeError(w, 503, "origin_identity_unavailable")
		return
	}
	code, raw, err := s.runtimeHTTPRequest(r.Context(), p, token, "GET", runtimeBasePath(p.RuntimeID)+"/operations/"+url.PathEscape(nativeID), "", nil)
	if err != nil || code != 200 {
		if code == 401 || code == 403 || code == 404 {
			writeError(w, code, "provider_receipt_unavailable")
			return
		}
		writeError(w, 502, "provider_receipt_unavailable")
		return
	}
	if !s.runtimeProfileCurrent(p, token) || !s.sessionAccessCurrent(r, g) {
		writeError(w, 409, "session_authority_changed")
		return
	}
	if !writeCommonReceipt(w, raw, r.PathValue("request"), nativeID, 200, nil, p) {
		writeError(w, 502, "provider_contract_unavailable")
	}
}
