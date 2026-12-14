// Package httpapi implements the browser-facing HTTP contract.
package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jordanhubbard/webmux/server/internal/ai"
	"github.com/jordanhubbard/webmux/server/internal/auth"
	"github.com/jordanhubbard/webmux/server/internal/authhandoff"
	"github.com/jordanhubbard/webmux/server/internal/browser"
	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/credentialhub"
	"github.com/jordanhubbard/webmux/server/internal/desktop"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
	"github.com/jordanhubbard/webmux/server/internal/macbridge"
	"github.com/jordanhubbard/webmux/server/internal/maccoord"
	"github.com/jordanhubbard/webmux/server/internal/macsetup"
	"github.com/jordanhubbard/webmux/server/internal/netguard"
	"github.com/jordanhubbard/webmux/server/internal/resourcestats"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/upload"
	"github.com/jordanhubbard/webmux/server/internal/usbforward"
)

type Server struct {
	macObserver         *maccoord.Runtime
	migrations          migrationRuntime
	statistics          *resourcestats.Collector
	hardware            hardwareSampler
	operation           operationRuntime
	evaluatorMu         sync.Mutex
	evaluators          map[string]*evaluator.Engine
	evaluatorCancel     context.CancelFunc
	evaluatorDone       chan struct{}
	presentation        presentationWindows
	credentialVault     *credentialhub.Vault
	credentialGate      credentialExchangeGate
	sessionCoord        sessionCoordination
	nodeDiscovery       nodeDiscoveryRuntime
	peerRoots           *x509.CertPool // nil uses the OS trust store; isolated embedded clients may supply roots.
	macMu               sync.Mutex
	macStatus           macbridge.Status
	macCancel           context.CancelFunc
	macStartupComplete  <-chan struct{}
	macDone             chan struct{}
	macClient           *http.Client
	browserProfileMu    sync.Mutex
	clientMu            sync.Mutex
	clientSockets       map[string]*clientConnection
	clientFacts         map[string]clientSnapshot
	macSetup            macsetup.Manager
	usbLeases           usbforward.LeaseManager
	restart             func() error
	handoffs            authhandoff.Manager
	browsers            browser.Manager
	store               *storage.Store
	auth                *auth.Service
	name                string
	secure              bool
	webDir              string
	webFS               fs.FS
	passwordSlots       chan struct{}
	logger              *slog.Logger
	sessions            *session.Broker
	vnc                 *desktop.Broker
	rdp                 *desktop.Broker
	targets             *netguard.Guard
	uploads             *upload.Service
	ai                  *ai.Service
	socketMu            sync.Mutex
	sockets             map[*websocket.Conn]struct{}
	socketWorkers       sync.WaitGroup
	closing             bool
	closeOnce           sync.Once
	closeErr            error
	commonCodex         commonCodexState
	managedCodex        codexManagedRegistry
	nativeBridgeSecret  [32]byte
	nativeBridgeStreams map[string]int
	nativeRequests      map[string]int
	nativeActivity      map[string]int
}

type Options struct {
	// PeerRoots explicitly overrides peer trust for an embedded deployment. Nil
	// uses OS roots plus an optional private config/tls/peer-roots.pem CA bundle.
	PeerRoots *x509.CertPool
	// Optional embedding hooks; never configured through browser or peer input.
	AIHTTPClient  *http.Client
	AIEnvironment func(string) string
	Restart       func() error
	Name          string
	SecureMode    bool
	JWTSecret     string
	Logger        *slog.Logger
	WebDir        string
	WebFS         fs.FS
}

func New(store *storage.Store, options Options) (*Server, error) {
	if options.PeerRoots == nil {
		roots, err := loadPeerRoots(store)
		if err != nil {
			return nil, err
		}
		options.PeerRoots = roots
	}
	var nativeSecret [32]byte
	if _, err := rand.Read(nativeSecret[:]); err != nil {
		return nil, err
	}
	service, err := auth.New(store, options.JWTSecret)
	if err != nil {
		return nil, err
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	sessions, err := session.New(store, logger)
	if err != nil {
		return nil, err
	}
	vnc, err := desktop.New(store, desktop.VNC)
	if err != nil {
		return nil, err
	}
	rdp, err := desktop.New(store, desktop.RDP)
	if err != nil {
		return nil, err
	}
	result := &Server{hardware: &hostmetrics.Sampler{}, nativeBridgeSecret: nativeSecret, sessionCoord: sessionCoordination{service: coordination.New(store.Home), bindings: map[string]coordinationProjectObservation{}}, usbLeases: usbforward.LeaseManager{Store: store}, restart: options.Restart, store: store, auth: service, name: options.Name, secure: options.SecureMode, webDir: options.WebDir, webFS: options.WebFS, passwordSlots: make(chan struct{}, 2), logger: logger, sessions: sessions, vnc: vnc, rdp: rdp, targets: netguard.New(os.Getenv("WEBMUX_ALLOW_LOCAL_TARGETS") == "1"), uploads: upload.New(store), ai: ai.New(options.AIEnvironment, options.AIHTTPClient), credentialVault: credentialhub.New(store.Home), peerRoots: options.PeerRoots, clientSockets: make(map[string]*clientConnection), clientFacts: make(map[string]clientSnapshot)}
	result.macObserver = maccoord.OpenRuntime(store.ConfigPath("mac-observation.json"), nil)
	result.sessionCoord.service.AdmissionGate = result.standaloneAdmission
	result.statistics = resourcestats.New(store.Home, logger)
	result.sessionCoord.service.Policy = result.coordinatorEnabled
	result.resetCoordinatorEpoch(result.coordinatorEnabled())
	return result, nil
}

// MarkCleanShutdown records a deliberate process exit in the session
// document. A kill, panic, or reboot skips it and the next start resumes
// interrupted sessions from the last checkpoint.
func (s *Server) MarkCleanShutdown() error {
	return s.sessions.MarkCleanShutdown()
}

func (s *Server) RestoreSessions() error {
	// Persisted viewers are reattached by WebMux itself. External launchers
	// are not started, and a saved external tmux session is not killed.
	return errors.Join(s.sessions.Restore(), s.vnc.Restore(), s.rdp.Restore())
}
func (s *Server) StartSlave(host string, port int) error {
	_, err := s.sessions.ResetForSlave(host, port)
	return err
}
func (s *Server) Close() error {
	s.macSetup.Close()
	statisticsErr := s.statistics.Close()
	s.stopOperatingModes()
	s.evaluatorMu.Lock()
	cancel, done := s.evaluatorCancel, s.evaluatorDone
	s.evaluatorMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	s.closeCommonCodex()
	if s.sessionCoord.cancel != nil {
		s.sessionCoord.cancel()
		<-s.sessionCoord.done
	}
	managedErr := s.closeManagedCodex()
	coordinationErr := s.sessionCoord.service.Close()
	_ = s.stopNodeDiscovery(true)
	s.stopMacBridge()
	return errors.Join(managedErr, coordinationErr, statisticsErr, s.closeSocketsAndSessions())
}

// router wraps ServeMux and records every registered pattern so tests can
// compare the real route set with the discovery catalog (api_discovery.go).
type router struct {
	*http.ServeMux
	patterns []string
}

func (r *router) Handle(pattern string, h http.Handler) {
	r.patterns = append(r.patterns, pattern)
	r.ServeMux.Handle(pattern, h)
}

func (r *router) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	r.Handle(pattern, http.HandlerFunc(h))
}

func (s *Server) routes() *router {
	mux := &router{ServeMux: http.NewServeMux()}
	s.registerStatistics(mux)
	s.registerOperatingMode(mux)
	s.registerCoordinatorTasks(mux)
	s.registerClaudeCoordinator(mux)
	s.registerPiCoordinator(mux)
	s.registerOpenCodeCoordinator(mux)
	mux.Handle("GET /api/coordinator/hardware", s.protected(false, s.coordinatorHandler(s.getHostMetrics)))
	s.registerSessionLogs(mux)
	s.registerEvaluator(mux)
	s.registerFederation(mux)
	s.registerNativeBridge(mux)
	s.registerSessionAccess(mux)
	s.registerPresentation(mux)
	s.registerCommonPeers(mux)
	mux.Handle("GET /api/saved-connections", s.protected(false, s.listSavedConnections))
	mux.Handle("GET /api/session-coordination/projects/{id}", s.protected(false, s.getMACProject))
	s.registerMacBridge(mux)
	s.registerCredentialHub(mux)
	mux.Handle("GET /api/session-coordination", s.protected(false, s.coordinatorHandler(s.getSessionCoordination)))
	mux.Handle("POST /api/session-coordination/messages", s.protected(false, s.coordinatorHandler(s.sendSessionCoordinationMessage)))
	mux.Handle("GET /api/session-coordination/policy", s.protected(false, s.getSessionCoordinationPolicy))
	mux.Handle("PUT /api/session-coordination/policy", s.protected(false, s.setSessionCoordinationPolicy))
	mux.HandleFunc("POST "+nodeIdentityPath, s.proveNodeIdentity)
	mux.Handle("POST /api/servers/{server}/verify-identity", s.protected(false, s.enrollNodePeer))
	mux.Handle("GET /api/discovered-nodes", s.protected(false, s.getDiscoveredNodes))
	s.registerUSBForwardings(mux)
	mux.Handle("GET /api/setup/macos", s.protected(false, s.getMacSetup))
	mux.Handle("POST /api/setup/macos", s.protected(false, s.macSetupAction))
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "ok", "name": s.name})
	})
	mux.HandleFunc("GET /api/auth/status", s.authStatus)
	mux.Handle("GET /api/server-info", s.protected(false, s.serverInfo))
	limited := newLimiter(10, authWindow)
	mux.Handle("POST /api/auth/login", limited.wrap(http.HandlerFunc(s.login)))
	mux.Handle("POST /api/auth/bootstrap", limited.wrap(http.HandlerFunc(s.bootstrap)))
	mux.Handle("POST /api/auth/register", limited.wrap(s.protected(true, s.register)))
	mux.Handle("POST /api/auth/refresh", s.protected(false, s.refresh))
	mux.Handle("GET /api/auth/me", s.protected(false, s.me))
	mux.Handle("GET /api/auth/users", s.protected(true, s.users))
	mux.Handle("DELETE /api/auth/users/{username}", s.protected(true, s.deleteUser))
	mux.Handle("POST /api/auth/ticket", s.protected(false, s.issueTicket))
	mux.Handle("GET /api/hosts", s.protected(false, s.listHosts))
	mux.Handle("GET /api/clients", s.protected(false, s.listClients))
	mux.Handle("POST /api/clients/enroll", s.protected(false, s.enrollClient))
	mux.Handle("POST /api/clients/pair-code", http.HandlerFunc(s.clientPairCode))
	mux.Handle("GET /api/clients/connect", http.HandlerFunc(s.clientSocket))
	mux.Handle("POST /api/clients/{id}/refresh", s.protected(false, s.refreshClient))
	mux.Handle("DELETE /api/clients/{id}", s.protected(false, s.revokeClient))
	mux.Handle("POST /api/hosts/{id}/client", s.protected(false, s.bindClient))
	mux.Handle("DELETE /api/hosts/{id}/client", s.protected(false, s.unbindClient))
	mux.Handle("POST /api/hosts", s.protected(false, s.createHost))
	mux.Handle("PUT /api/hosts/{id}", s.protected(false, s.updateHost))
	mux.Handle("DELETE /api/hosts/{id}", s.protected(false, s.deleteHost))
	mux.Handle("GET /api/keys", s.protected(false, s.listKeys))
	mux.Handle("POST /api/keys", s.protected(false, s.createKey))
	mux.Handle("POST /api/sessions/{id}/files", s.protected(false, s.terminalFile))
	mux.Handle("POST /api/upload", s.protected(false, s.uploadFile))
	mux.Handle("GET /api/ai/status", s.protected(false, s.aiStatus))
	mux.Handle("POST /api/ai/chat", s.protected(false, s.coordinatorHandler(s.aiChat)))
	mux.Handle("DELETE /api/keys/{id}", s.protected(false, s.deleteKey))
	mux.Handle("GET /api/config", s.protected(false, s.getSettings))
	mux.Handle("PUT /api/config", s.protected(false, s.updateSettings))
	mux.Handle("GET /api/config/layout", s.protected(false, s.getLayout))
	mux.Handle("PUT /api/config/layout", s.protected(false, s.updateLayout))
	mux.Handle("GET /api/config/fonts/{index}", s.protected(false, s.getFont))
	mux.Handle("GET /api/events", s.protected(false, s.streamEvents))
	mux.Handle("GET /api/sessions", s.protected(false, s.listSessions))
	mux.Handle("GET /api/sessions/templates", s.protected(false, s.listTemplates))
	mux.Handle("GET /api/sessions/templates/{id}", s.protected(false, s.getTemplate))
	mux.Handle("POST /api/sessions", s.protected(false, s.createSession))
	mux.Handle("GET /api/sessions/{id}", s.protected(false, s.getSession))
	mux.Handle("PATCH /api/sessions/{id}", s.protected(false, s.patchSession))
	mux.Handle("DELETE /api/sessions/{id}", s.protected(false, s.deleteSession))
	mux.Handle("POST /api/sessions/{id}/reconnect", s.protected(false, s.reconnectSession))
	mux.Handle("GET /api/session-external-attachments/{id}", s.protected(false, s.externalAttachmentPreview))
	mux.Handle("POST /api/sessions/{id}/local-stop", s.protected(false, s.stopLocalSession))
	mux.Handle("GET /api/session-recovery/{id}", s.protected(false, s.getSessionRecovery))
	mux.Handle("POST /api/session-recovery/{id}", s.protected(false, s.recoverSession))
	mux.Handle("PATCH /api/session-recovery/{id}", s.protected(false, s.patchRecovery))
	mux.Handle("GET /api/session-checkpoints/{id}", s.protected(false, s.listCheckpoints))
	mux.Handle("POST /api/session-checkpoints/{id}", s.protected(false, s.editCheckpoint))
	mux.Handle("PATCH /api/session-checkpoints/{id}/{checkpoint}", s.protected(false, s.editCheckpoint))
	mux.Handle("DELETE /api/session-checkpoints/{id}/{checkpoint}", s.protected(false, s.editCheckpoint))
	mux.Handle("POST /api/session-checkpoints/{id}/{checkpoint}/restore", s.protected(false, s.restoreCheckpoint))
	mux.HandleFunc("GET /api/term/{id}", s.terminalSocket)
	mux.Handle("GET /api/agents/config", s.protected(false, s.getAgentConfig))
	mux.Handle("GET /api/coordination", s.protected(false, s.coordinatorHandler(s.getCoordination)))
	mux.Handle("POST /api/coordination/attach", s.protected(false, s.coordinatorHandler(s.attachCoordinatedSession)))
	mux.Handle("GET /api/agents/sessions", s.protected(false, s.coordinatorHandler(s.listAgents)))
	mux.Handle("GET /api/agents/{agentId}/sessions", s.protected(false, s.coordinatorHandler(s.listAgents)))
	mux.Handle("POST /api/agents/{agentId}/attach", s.protected(false, s.coordinatorHandler(s.attachAgent)))
	mux.Handle("POST /api/agents/{agentId}/scratch", s.protected(false, s.coordinatorHandler(s.scratchAgent)))
	mux.Handle("GET /api/sessions/{id}/browser/profiles", s.protected(false, s.browserProfiles))
	mux.Handle("POST /api/sessions/{id}/browser/profiles", s.protected(false, s.browserProfiles))
	mux.Handle("DELETE /api/sessions/{id}/browser/profiles", s.protected(false, s.browserProfiles))
	mux.Handle("POST /api/sessions/{id}/browser", s.protected(false, s.browserAction))
	mux.Handle("DELETE /api/sessions/{id}/browser", s.protected(false, s.browserAction))
	mux.Handle("POST /api/sessions/{id}/auth-handoff", s.protected(false, s.authHandoff))
	mux.Handle("DELETE /api/sessions/{id}/auth-handoff", s.protected(false, s.authHandoff))
	s.registerDesktops(mux)
	mux.HandleFunc("GET /api/vnc/ws/{id}", s.vncSocket)
	mux.HandleFunc("GET /api/rdp/ws/{id}", s.rdpSocket)
	if s.webDir != "" || s.webFS != nil {
		mux.HandleFunc("GET /", s.serveUI)
	}
	s.registerDiscovery(mux)
	return mux
}

func (s *Server) Handler() http.Handler {
	mux := s.routes().ServeMux
	// Viewport polling and individual key events must not consume the budget
	// for login, configuration, or terminal connections. Both paths remain limited.
	general := newLimiter(300, globalWindow).wrap(mux)
	discovery := newLimiter(1200, globalWindow).wrap(mux)
	interactive := newLimiter(1800, globalWindow).wrap(mux)
	return s.cors(apiPaths(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if pattern == "GET /api/coordination" || pattern == "GET /api/servers" || pattern == "GET /api/servers/{server}/sessions" || pattern == "GET /api/federation/sessions" {
			discovery.ServeHTTP(w, r)
			return
		}
		if pattern == "POST /api/sessions/{id}/browser" || pattern == "DELETE /api/sessions/{id}/browser" {
			interactive.ServeHTTP(w, r)
			return
		}
		general.ServeHTTP(w, r)
	})))
}

// Express accepts trailing slashes on API routes without redirecting. Preserve
// that behavior, but don't strip a slash encoded inside an identifier (%2F).
func apiPaths(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && strings.HasSuffix(r.URL.EscapedPath(), "/") {
			clone := r.Clone(r.Context())
			clone.URL.Path = strings.TrimRight(clone.URL.Path, "/")
			clone.URL.RawPath = strings.TrimRight(clone.URL.RawPath, "/")
			r = clone
		}
		next.ServeHTTP(w, r)
	})
}

type authenticatedHandler func(http.ResponseWriter, *http.Request, string)

func (s *Server) protected(admin bool, next authenticatedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var started time.Time
		var configTime, verifyTime, beforeHandler time.Duration
		var enteredHandler bool
		if r.Pattern == "DELETE /api/sessions/{id}" && s.logger.Enabled(r.Context(), slog.LevelDebug) {
			started = time.Now()
			defer func() {
				s.logger.DebugContext(r.Context(), "session deletion authorization phases",
					"auth_config_ns", configTime.Nanoseconds(),
					"verify_ns", verifyTime.Nanoseconds(),
					"before_handler_ns", beforeHandler.Nanoseconds(),
					"entered_handler", enteredHandler,
					"protected_total_ns", time.Since(started).Nanoseconds())
			}()
		}
		config, err := auth.LoadConfig(s.store)
		if !started.IsZero() {
			configTime = time.Since(started)
		}
		if err != nil {
			s.internalError(w, err)
			return
		}
		if config.Auth.Mode == "none" {
			if admin {
				writeError(w, 401, "Unauthorized")
				return
			}
			if !started.IsZero() {
				beforeHandler = time.Since(started)
				enteredHandler = true
			}
			next(w, r, "anonymous")
			return
		}
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") || len(header) == len("Bearer ") {
			writeError(w, 401, "Unauthorized")
			return
		}
		var verifyStarted time.Time
		if !started.IsZero() {
			verifyStarted = time.Now()
		}
		username, err := s.auth.Verify(strings.TrimPrefix(header, "Bearer "))
		if !started.IsZero() {
			verifyTime = time.Since(verifyStarted)
		}
		if err != nil || !config.HasUser(username) {
			writeError(w, 401, "Invalid or expired token")
			return
		}
		if admin && !auth.IsAdmin(config.Auth.Users, username) {
			writeError(w, 403, "Admin privileges required")
			return
		}
		if !started.IsZero() {
			beforeHandler = time.Since(started)
			enteredHandler = true
		}
		next(w, r, username)
	})
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.secure {
			w.Header().Add("Vary", "Origin")
			if origin := r.Header.Get("Origin"); origin != "" {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", "GET,HEAD,PUT,PATCH,POST,DELETE")
				w.Header().Add("Vary", "Access-Control-Request-Headers")
				if headers := r.Header.Get("Access-Control-Request-Headers"); headers != "" {
					w.Header().Set("Access-Control-Allow-Headers", headers)
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	return decodeJSONLimit(w, r, out, 1<<20)
}
func decodeJSONLimit(w http.ResponseWriter, r *http.Request, out any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(out); err != nil {
		jsonError(w, err)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = errors.New("multiple JSON values")
		}
		jsonError(w, err)
		return false
	}
	return true
}

func jsonError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, 413, "Request body too large")
		return
	}
	writeError(w, 400, "Invalid JSON request body")
}

func writeJSON(w http.ResponseWriter, code int, value any) {
	encoded, err := json.Marshal(value)
	if err != nil {
		code = http.StatusInternalServerError
		encoded = []byte(`{"error":"Internal server error"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write(append(encoded, '\n'))
}

func writeError(w http.ResponseWriter, code int, message string) {
	writeJSON(w, code, map[string]string{"error": message})
}

func (s *Server) internalError(w http.ResponseWriter, err error) {
	s.logger.Error("request failed", "error", err)
	writeError(w, 500, "Internal server error")
}

func (s *Server) event(fields map[string]any) {
	if err := s.store.AppendEvent(fields); err != nil {
		s.logger.Error("audit event failed", "error", err)
	}
}
