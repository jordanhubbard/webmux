package recovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// WorkSourceInfo is routing metadata, not a process or execution permit. The
// child-owned endpoint must answer a fresh authenticated challenge every time.
type WorkSourceInfo struct {
	CLI      string `json:"cli,omitempty"`
	Endpoint string `json:"endpoint"`
	Instance string `json:"instance"`
}
type WorkSourceSnapshot struct {
	OpenCode       *OpenCodeStatus `json:"opencode,omitempty"`
	MCPServer      string          `json:"mcp_server,omitempty"`
	MCPPublicKey   string          `json:"mcp_public_key,omitempty"`
	Pi             *PiStatus       `json:"pi,omitempty"`
	Instance       string          `json:"instance"`
	Nonce          string          `json:"nonce"`
	CLI            string          `json:"cli"`
	Version        string          `json:"version"`
	NativeSession  string          `json:"native_session_id,omitempty"`
	NativeEvidence string          `json:"native_evidence"`
	Directory      string          `json:"directory"`
	Platform       string          `json:"platform"`
	ObservedAt     time.Time       `json:"observed_at"`
	MAC            string          `json:"mac"`
}
type workSourceChallenge struct {
	OpenCode *OpenCodeAdviceAction `json:"opencode_action,omitempty"`
	Pi       *PiAdviceAction       `json:"pi_action,omitempty"`
	Session  string                `json:"session_id"`
	Instance string                `json:"instance"`
	Nonce    string                `json:"nonce"`
	MAC      string                `json:"mac"`
}

func workSourceMAC(key string, value any) string {
	raw, _ := json.Marshal(value)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}
func sourceOpaque(value string) bool {
	if len(value) != 32 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
func (s WorkSourceSnapshot) Valid() bool {
	if !sourceOpaque(s.Instance) || !sourceOpaque(s.Nonce) || CLIName(s.CLI) != s.CLI || s.CLI == "" || len(s.Version) > 512 || !utf8.ValidString(s.Version) || strings.ContainsFunc(s.Version, unicode.IsControl) || !filepath.IsAbs(s.Directory) || len(s.Directory) > 4096 || !utf8.ValidString(s.Directory) || strings.ContainsFunc(s.Directory, unicode.IsControl) || s.Platform != runtime.GOOS || s.ObservedAt.IsZero() {
		return false
	}
	if s.MCPPublicKey != "" && (!workerbinding.ValidPublicKey(s.MCPPublicKey) || s.CLI != "codex" || s.Version != "codex-cli "+workerbinding.CodexVersion) {
		return false
	}
	if s.MCPServer != "" && (s.MCPServer != workerbinding.SharedServer || s.MCPPublicKey == "") {
		return false
	}
	if s.NativeSession != "" && !ValidNativeID(s.CLI, s.NativeSession) {
		return false
	}
	if s.Pi != nil && (s.CLI != "pi" || s.Version != "0.84.2" || !s.Pi.valid() || s.Pi.Session != s.NativeSession || s.NativeEvidence != "native-hook") {
		return false
	}
	if s.OpenCode != nil && (s.CLI != "opencode" || !openCodeSteeringVersion(s.Version) || !s.OpenCode.valid() || s.OpenCode.Session != s.NativeSession || !sameDirectory(s.OpenCode.Directory, s.Directory) || s.NativeEvidence != "native-api") {
		return false
	}
	return s.NativeEvidence == "unavailable" || s.NativeEvidence == "launch-selector" || s.NativeEvidence == "process-state" || s.NativeEvidence == "native-hook" || s.NativeEvidence == "native-selection" || s.NativeEvidence == "native-api"
}

// VerifyWorkSourceSnapshot validates the provider's authenticated projection.
// Liveness additionally requires the fresh nonce exchange and retained endpoint
// check performed by the work-source RPC; a stored snapshot is not a permit.
func VerifyWorkSourceSnapshot(snapshot WorkSourceSnapshot, key string) bool {
	mac := snapshot.MAC
	snapshot.MAC = ""
	return sourceOpaque(key) && snapshot.Valid() && hmac.Equal([]byte(mac), []byte(workSourceMAC(key, snapshot))) && !snapshot.ObservedAt.After(time.Now().Add(5*time.Second)) && time.Since(snapshot.ObservedAt) <= 5*time.Second
}

type cliWorkSource struct {
	openCodeNative *openCodeObserver
	bindingServer  string
	bindingFile    string
	bindingPublic  string
	bindingCleanup func()
	mu             sync.Mutex
	once           sync.Once
	alive          bool
	closed         bool
	event          Event
	session, key   string
	info           WorkSourceInfo
	server         *http.Server
	pi             func() (PiStatus, error)
	piNative       *piObserver
	piPID          int
}

func (s *cliWorkSource) setOpenCodeObserver(observer *openCodeObserver) {
	if s == nil || observer == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && s.event.CLI == "opencode" {
		s.openCodeNative = observer
	}
}

func (s *cliWorkSource) setPiObserver(observer *piObserver, pid int) {
	if s == nil || observer == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && s.event.CLI == "pi" {
		s.pi = func() (PiStatus, error) { return observer.read(pid) }
		s.piNative, s.piPID = observer, pid
	}
}

func (s *cliWorkSource) setBindingServer(server string) {
	if s == nil || server != workerbinding.SharedServer {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && s.bindingPublic != "" {
		s.bindingServer = server
	}
}

// The wrapper prepares a unique endpoint, activates it after child start, and closes
// the endpoint immediately when cmd.Wait returns, before processing completion
// events. One random instance belongs to this invocation, never to its shell.
func prepareCLIWorkSource(event Event) (*cliWorkSource, error) {
	session, key := os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY")
	if !nativeUUID.MatchString(session) || !sourceOpaque(key) {
		return nil, errors.New("native worker identity unavailable")
	}
	instance, err := NewInstance()
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &cliWorkSource{alive: false, event: event, session: session, key: key, info: WorkSourceInfo{CLI: event.CLI, Endpoint: "http://" + listener.Addr().String() + "/work-source", Instance: instance}}
	if (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && event.CLI == "codex" && event.Version == "codex-cli "+workerbinding.CodexVersion {
		s.bindingFile, s.bindingPublic, s.bindingCleanup, err = workerbinding.New(instance)
		if err != nil {
			_ = listener.Close()
			return nil, err
		}
	}
	s.server = &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: time.Second, ReadTimeout: time.Second, WriteTimeout: 12 * time.Second, IdleTimeout: time.Second, MaxHeaderBytes: 4096}
	if _, err = updateHostState(session, key, false, func(state *HostState) error {
		if len(state.WorkSources) >= 16 {
			return errors.New("native worker source registry is full")
		}
		if state.WorkSources == nil {
			state.WorkSources = map[string]WorkSourceInfo{}
		}
		if _, exists := state.WorkSources[s.info.Instance]; exists {
			return errors.New("native worker instance already exists")
		}
		state.WorkSources[s.info.Instance] = s.info
		return nil
	}); err != nil {
		_ = listener.Close()
		if s.bindingCleanup != nil {
			s.bindingCleanup()
		}
		return nil, err
	}
	go func() { _ = s.server.Serve(listener) }()
	return s, nil
}
func (s *cliWorkSource) activate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.alive = true
	}
}

// The scoped bridge can be prepared before child start and remain live after
// activation. Neither phase alone is an offer or execution permit.
func (s *cliWorkSource) availableForBinding() error {
	if s == nil {
		return errors.New("native wrapper is unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.bindingFile == "" {
		return errors.New("native wrapper binding changed")
	}
	return nil
}

func (s *cliWorkSource) update(event Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alive {
		s.event = event
	}
}
func (s *cliWorkSource) close() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		s.mu.Lock()
		s.alive = false
		s.closed = true
		s.mu.Unlock()
		_ = s.server.Close()
		if s.bindingCleanup != nil {
			s.bindingCleanup()
		}
		// A late old-child cleanup must not erase its replacement's endpoint.
		_, _ = updateHostState(s.session, s.key, false, func(state *HostState) error {
			if current, exists := state.WorkSources[s.info.Instance]; exists && current == s.info {
				delete(state.WorkSources, s.info.Instance)
			}
			return nil
		})
	})
}
func (s *cliWorkSource) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" || (r.URL.Path != "/work-source" && r.URL.Path != "/pi-action-v1" && r.URL.Path != "/opencode-action-v1") || r.URL.RawQuery != "" {
		w.WriteHeader(404)
		return
	}
	var q workSourceChallenge
	limit := int64(2048)
	if r.URL.Path == "/pi-action-v1" || r.URL.Path == "/opencode-action-v1" {
		limit = 32 << 10
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&q) != nil {
		w.WriteHeader(400)
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		w.WriteHeader(400)
		return
	}
	mac := q.MAC
	q.MAC = ""
	if q.Session != s.session || q.Instance != s.info.Instance || !sourceOpaque(q.Nonce) || !hmac.Equal([]byte(mac), []byte(workSourceMAC(s.key, q))) {
		w.WriteHeader(403)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.alive {
		w.WriteHeader(409)
		return
	}
	if r.URL.Path == "/opencode-action-v1" {
		if q.Pi != nil {
			w.WriteHeader(400)
			return
		}
		result := s.openCodeAction(r.Context(), q.OpenCode)
		result.MAC = workSourceMAC(s.key, result)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
		return
	}
	if q.OpenCode != nil {
		w.WriteHeader(400)
		return
	}
	if r.URL.Path == "/pi-action-v1" {
		result := s.piAction(r.Context(), q.Pi)
		result.MAC = workSourceMAC(s.key, result)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
		return
	}
	if q.Pi != nil {
		w.WriteHeader(400)
		return
	}
	snapshot := WorkSourceSnapshot{MCPServer: s.bindingServer, MCPPublicKey: s.bindingPublic, Instance: s.info.Instance, Nonce: q.Nonce, CLI: s.event.CLI, Version: s.event.Version, NativeSession: s.event.SessionID, NativeEvidence: s.event.NativeEvidence, Directory: s.event.Cwd, Platform: runtime.GOOS, ObservedAt: time.Now().UTC()}
	if s.openCodeNative != nil {
		snapshot.NativeEvidence = "unavailable"
		if current, err := s.openCodeNative.read(r.Context()); err == nil {
			snapshot.OpenCode = &current
			snapshot.NativeSession, snapshot.NativeEvidence = current.Session, "native-api"
		}
	}
	if s.pi != nil {
		// Never project a cached active run as fresh execution authority.
		snapshot.NativeEvidence = "unavailable"
		if current, err := s.pi(); err == nil && piObservedStateFile(current, s.event.Cwd) != "" {
			snapshot.Pi = &current
			snapshot.NativeSession, snapshot.NativeEvidence = current.Session, "native-hook"
		}
	}
	if !snapshot.Valid() {
		w.WriteHeader(409)
		return
	}
	snapshot.MAC = workSourceMAC(s.key, snapshot)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(snapshot)
}

// A key is never sent to the loopback endpoint. A stale/reused port sees only
// a nonce and its HMAC and cannot steal the provider's recovery credential.
func readCLIWorkSource(parent context.Context, session, key string, info *WorkSourceInfo) (WorkSourceSnapshot, error) {
	var out WorkSourceSnapshot
	refused := errors.New("live native worker source is unavailable; cached activity grants no worker availability")
	if info == nil || !sourceOpaque(info.Instance) || !sourceOpaque(key) || !nativeUUID.MatchString(session) {
		return out, refused
	}
	target, err := url.Parse(info.Endpoint)
	if err != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || target.Port() == "" || target.Path != "/work-source" || target.User != nil || target.RawQuery != "" || target.Fragment != "" || target.RawPath != "" {
		return out, refused
	}
	nonce, err := NewInstance()
	if err != nil {
		return out, err
	}
	q := workSourceChallenge{Session: session, Instance: info.Instance, Nonce: nonce}
	q.MAC = workSourceMAC(key, q)
	body, _ := json.Marshal(q)
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, "POST", info.Endpoint, bytes.NewReader(body))
	if err != nil {
		return out, refused
	}
	request.Header.Set("Content-Type", "application/json")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return out, refused
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 8193))
	if err != nil || len(raw) > 8192 || response.StatusCode != 200 || json.Unmarshal(raw, &out) != nil {
		return WorkSourceSnapshot{}, refused
	}
	mac := out.MAC
	out.MAC = ""
	if !out.Valid() || out.Instance != info.Instance || out.Nonce != nonce || !hmac.Equal([]byte(mac), []byte(workSourceMAC(key, out))) || out.ObservedAt.After(time.Now().Add(5*time.Second)) || time.Since(out.ObservedAt) > 5*time.Second {
		return WorkSourceSnapshot{}, refused
	}
	out.MAC = mac
	return out, nil
}

// Explicit MCP restrictions keep their legacy source path. They never publish a
// signing key for a registration which NativeLaunch intentionally did not add.
func (s *cliWorkSource) disableBinding() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bindingCleanup != nil {
		s.bindingCleanup()
	}
	s.bindingFile, s.bindingPublic, s.bindingCleanup = "", "", nil
	s.bindingServer = ""
}
