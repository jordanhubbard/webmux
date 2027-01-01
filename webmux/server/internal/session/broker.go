package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/agent"
	"github.com/jordanhubbard/webmux/server/internal/browseropen"
	"github.com/jordanhubbard/webmux/server/internal/config"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/templates"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
	"github.com/jordanhubbard/webmux/server/internal/terminalclipboard"
)

type process interface {
	io.ReadWriteCloser
	Resize(int, int) error
	Wait() terminal.Exit
}

// Process is an owned native terminal process supplied by a trusted launcher.
type Process = process
type launchFunc func(terminal.LaunchRequest, string) (process, error)
type terminalInput struct {
	data  string
	epoch uint64
}

type run struct {
	inputReady         chan struct{}
	inputReadyOnce     sync.Once
	inputDisplaySeen   bool
	awaitInitialShell  bool
	restartOldInstance string
	inputNonce         string
	inputEpoch         atomic.Uint64
	restarting         atomic.Bool
	inputGate          chan struct{}

	recoveryPolling     bool
	shellExitEvidence   bool
	recoveryReady       bool
	recoveryRevision    uint64
	recoveryControl     *recovery.Event
	recoveryError       string
	recoveryWarning     string
	autoAttempted       string
	autoRefresh         *automaticRefresh
	startupTaskRecovery bool
	recoveryDecoder     recovery.Decoder
	clipboardDecoder    terminalclipboard.Decoder
	clipboardRead       *clipboardRead
	browserDecoder      browseropen.Decoder
	process             process
	initial             string
	timer               *time.Timer
	first               bool
	input               chan terminalInput
	stopped             chan struct{}
	stopOnce            sync.Once
	inputBytes          atomic.Int64
	generation          uint64
	log                 *transcriptLog
	replayUntil         time.Time
	moshOutput          string
	programStatus       programStatusTracker
	moshScreen          bool
	moshFailed          bool
}

func (r *run) releaseStartupInput() {
	if r.inputReady != nil {
		r.inputReadyOnce.Do(func() { close(r.inputReady) })
	}
}

func (r *run) stop() {
	r.stopOnce.Do(func() { close(r.stopped) })
	if r.timer != nil {
		r.timer.Stop()
	}
}

type entry struct {
	authorizeFirstLaunch func() error
	initialKeyPath       *string
	launchDone           chan struct{}
	localStopBusy        bool
	requiredRenderer     string
	rendererToken        string
	shellHelper          string
	shellPlatform        string
	historyRestored      bool
	shellReady           bool
	shellInstance        string
	replayScreen         replayScreen
	browserRequest       Event
	browserControlID     string
	browserExpires       time.Time
	value                Session
	run                  *run
	scrollback           string
	scrollbackUnits      int
	viewers              map[string]*Viewer
	focus                string
	generation           uint64
	logOperation         sync.Mutex
	resizeOperation      sync.Mutex
	lastTranscript       *transcriptLog
}

// Broker owns sessions and PTYs. Viewers do not own process lifetime. All map,
// state and persistence transitions share one lock; PTY reads/writes/close do
// not hold it. A run pointer is a generation token: old output and exit events
// can never mutate a reconnected or deleted session.
type Broker struct {
	managedMu          sync.Mutex
	externalProbe      func(context.Context, Session) (externalTmuxSnapshot, error)
	externalWait       func(context.Context, Session, externalTmuxSnapshot, process) error
	provisionMu        sync.Mutex
	coordinationLaunch func([]Session, Session) (*terminal.CoordinationAccess, error)
	localOwners        bool
	localOwnerScope    string
	stopLocal          terminal.LocalOwnerOperation
	inspectLocal       terminal.LocalOwnerOperation
	linuxLocalRPC      func(context.Context, recovery.RPCRequest) recovery.RPCResponse
	// unixProviderLive confirms tmux provider absence on Unix hosts that have
	// no verified local Stop (macOS and other non-Linux Unix).
	unixProviderLive func(context.Context, string) (bool, error)
	controlDir       string
	mu               sync.Mutex
	store            *storage.Store
	logger           *slog.Logger
	launch           launchFunc
	entries          map[string]*entry
	events           *eventHub
	order            []string
	recentDeletions  []sessionDeletion
	closed           bool
	workers          sync.WaitGroup
	openLog          func(string, string, bool) (transcriptSink, error)
	agents           *agent.Service
	agentMu          sync.Mutex
	policyStop       chan struct{}
	policyStarted    bool
	activity         map[agentActivityKey]pendingAgentActivity
	activityWake     chan struct{}

	// uncleanExit is decided once, from the session document left by the
	// previous process. It is not a preference and it is not cleared by a
	// later checkpoint; this process's own marker is written separately.
	uncleanExit       bool
	cleanExit         bool
	checkpointStarted bool
	processStarted    string
	bootID            string
}

func New(store *storage.Store, logger *slog.Logger) (*Broker, error) {
	var controlDir string
	if runtime.GOOS != "windows" {
		var err error
		controlDir, err = os.MkdirTemp("", "wm-ssh-")
		if err != nil {
			return nil, err
		}
	}
	launcher := terminal.Launcher{Store: store, ControlDir: controlDir}
	broker, err := newBroker(store, logger, func(request terminal.LaunchRequest, password string) (process, error) {
		return launcher.Launch(request, password)
	})
	if err != nil {
		if controlDir != "" {
			_ = os.RemoveAll(controlDir)
		}
		return nil, err
	}
	broker.controlDir = controlDir
	broker.localOwners = runtime.GOOS == "windows"
	if runtime.GOOS == "linux" {
		broker.linuxLocalRPC = recovery.HostRPC
	} else if runtime.GOOS != "windows" {
		broker.unixProviderLive = recovery.LocalProviderLive
	}
	if broker.localOwners {
		broker.localOwnerScope, _ = terminal.LocalExecutionScope()
	}
	broker.stopLocal, broker.inspectLocal = terminal.StopLocalOwner, terminal.InspectLocalOwner
	for _, e := range broker.entries {
		if broker.localOwners && ordinaryLocal(e.value) {
			e.value.LocalOwnerManaged = true
		}
		e.value.LocalOwnerAvailable = broker.localOwners && broker.localOwnerScope != ""
		if e.value.LocalScope != "" && e.value.LocalScope != broker.localOwnerScope {
			e.value.LocalOwnerAvailable = false
		}
	}
	return broker, nil
}

// NewWithLauncher embeds the broker with a trusted native process provider.
// The default New constructor retains its platform-specific execution setup.
func NewWithLauncher(store *storage.Store, logger *slog.Logger, launch func(terminal.LaunchRequest, string) (Process, error)) (*Broker, error) {
	if launch == nil {
		return nil, errors.New("native terminal launcher required")
	}
	return newBroker(store, logger, launchFunc(launch))
}
func newBroker(store *storage.Store, logger *slog.Logger, launch launchFunc) (*Broker, error) {
	if logger == nil {
		logger = slog.Default()
	}
	b := &Broker{store: store, logger: logger, launch: launch, entries: map[string]*entry{}, events: newEventHub(), openLog: openTranscript, agents: agent.New(store, logger), policyStop: make(chan struct{}), processStarted: currentProcessStarted(), bootID: currentBootID()}
	var saved document
	if err := store.ReadSessions(&saved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("load terminal sessions: %w", err)
	}
	b.recentDeletions = saved.RecentDeletions[max(0, len(saved.RecentDeletions)-maxRecentSessionDeletions):]
	b.uncleanExit = uncleanPrevious(saved.Lifecycle, observeProcess(saved.Lifecycle.PID))
	for _, s := range saved.Sessions {
		if s.ID == "" || b.entries[s.ID] != nil {
			return nil, errors.New("invalid or duplicate persisted session ID")
		}
		s = s.clone()
		if s.OriginalAdmission != "" || s.ManagedThread != "" {
			s.Persistent = false
			if s.State == "connected" || s.State == "connecting" {
				s.State = "disconnected"
			}
		}
		if s.Recovery != nil && (s.Recovery.Activity != nil || len(s.Recovery.Transcripts) > 0) {
			s.Recovery.Pending = true
			if s.Recovery.Disposition == "requested" || s.Recovery.Disposition == "continuing" {
				s.Recovery.Disposition = "execution-uncertain"
			} else {
				s.Recovery.Disposition = "interrupted"
			}
		}
		b.entries[s.ID] = &entry{value: s}
		b.order = append(b.order, s.ID)
	}
	return b, nil
}

// Restore is separate from construction so startup can validate listeners and
// TLS before reconnecting persisted sessions. Agent recovery is owned by the
// agent service and must never be inferred from a saved exec argv alone.
func (b *Broker) Restore() error {
	if err := b.EnforceAgentAccess(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	b.startPolicyLocked()
	b.startCheckpointLocked()
	if b.uncleanExit {
		b.logger.Warn("previous webmux exit was unclean; checking interrupted sessions for eligible recovery checkpoints")
	}
	for _, id := range append([]string(nil), b.order...) {
		if b.closed {
			return ErrClosed
		}
		e := b.entries[id]
		if e == nil {
			continue
		}
		if e.value.LocalOwnerManaged && (!e.value.LocalOwnerAvailable || e.value.LocalStop != nil) {
			continue
		}
		if e.run != nil {
			continue
		}
		if e.value.ManagedThread == "" && e.value.Persistent && e.value.Hostname != "" && !e.value.Agent() && (!e.value.HasSavedFields() || ExternalTmuxAttach(e.value.ExecArgv)) {
			_ = b.startLocked(e, "", "")
			if e.run != nil {
				e.run.startupTaskRecovery = true
			}
		}
	}
	if len(b.order) > 0 {
		return b.persistLocked()
	}
	return nil
}

func (b *Broker) ownedLocked(owner, id string) (*entry, error) {
	e := b.entries[id]
	if e == nil || e.value.Owner != owner {
		return nil, ErrNotFound
	}
	return e, nil
}
func (b *Broker) ownerEntriesLocked(owner string) []*entry {
	result := []*entry{}
	for _, id := range b.order {
		e := b.entries[id]
		if e.value.Owner == owner && !e.value.Agent() {
			result = append(result, e)
		}
	}
	return result
}
func (b *Broker) List(owner string) []Session {
	b.mu.Lock()
	defer b.mu.Unlock()
	result := []Session{}
	for _, e := range b.ownerEntriesLocked(owner) {
		result = append(result, e.value.clone())
	}
	return result
}
func (b *Broker) Get(owner, id string) (Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return Session{}, err
	}
	return e.value.clone(), nil
}

// NativeSelection is an in-memory ownership/run observation, never persisted
// authority. Callers seal it into an opaque, boot-bound freshness proof.
type NativeSelection struct {
	Session    Session
	Generation uint64
}

func (b *Broker) NativeSelections(owner string) []NativeSelection {
	b.mu.Lock()
	defer b.mu.Unlock()
	result := []NativeSelection{}
	for _, e := range b.ownerEntriesLocked(owner) {
		result = append(result, NativeSelection{Session: e.value.clone(), Generation: e.generation})
	}
	return result
}
func (b *Broker) NativeSelection(owner, id string) (NativeSelection, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return NativeSelection{}, err
	}
	return NativeSelection{Session: e.value.clone(), Generation: e.generation}, nil
}
func (b *Broker) Scrollback(owner, id string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return "", err
	}
	return e.scrollback, nil
}

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }
func uuid() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	bytes[6] = bytes[6]&15 | 64
	bytes[8] = bytes[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", bytes[:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:]), nil
}

func (b *Broker) Create(owner string, request CreateRequest) (Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.createLocked(owner, request, "", "")
}

type creationNotAdmitted struct{ error }

func (e creationNotAdmitted) Unwrap() error { return e.error }

func (b *Broker) createLocked(owner string, request CreateRequest, id, originalAdmission string) (created Session, createErr error) {
	beforeAdmission := true
	defer func() {
		if originalAdmission != "" && beforeAdmission && createErr != nil {
			createErr = creationNotAdmitted{createErr}
		}
	}()
	if b.closed {
		return Session{}, ErrClosed
	}
	if request.Transport == "local" {
		if request.HostID != "" || (request.Hostname != "" && request.Hostname != "localhost") || request.Username != "" || request.Password != "" || request.KeyID != "" || request.ExecCommand != "" || request.Port != 0 {
			return Session{}, invalid("local connections do not accept remote hosts, credentials, ports, or commands")
		}
		request.Hostname = "localhost"
	}
	if request.Username == "" && request.Transport != "local" {
		return Session{}, invalid("username is required")
	}
	if id == "" {
		var err error
		id, err = uuid()
		if err != nil {
			return Session{}, err
		}
	}
	if b.entries[id] != nil {
		return Session{}, ErrRecoveryConflict
	}
	if request.Port == 0 {
		request.Port = 22
	}
	if request.Cols == 0 {
		request.Cols = 80
	}
	if request.Rows == 0 {
		request.Rows = 24
	}
	if request.Transport == "" {
		request.Transport = "ssh"
	}
	if request.HostID != "" {
		var hosts struct {
			Hosts []struct {
				ID, Hostname string
				Port         int
				Mosh         bool `yaml:"mosh_allowed"`
			} `yaml:"hosts"`
		}
		if b.store.ReadConfig("hosts.yaml", &hosts) == nil {
			for _, host := range hosts.Hosts {
				if host.ID == request.HostID {
					request.Hostname, request.Port = host.Hostname, host.Port
					if request.Transport == "ssh" && host.Mosh {
						var app config.Document
						if b.store.ReadConfig("app.yaml", &app) == nil && config.AsObject(app.App["transport"])["prefer_mosh"] == true {
							request.Transport = "mosh"
						}
					}
					break
				}
			}
		}
	}
	limits, err := loadLimits(b.store)
	if err != nil {
		return Session{}, err
	}
	row, col, err := limits.next(b.ownerEntriesLocked(owner), request.Row, request.Col)
	if err != nil {
		return Session{}, err
	}
	title := request.Username + "@" + request.Hostname
	if request.Transport == "local" {
		title = "localhost · tmux"
		if runtime.GOOS == "windows" {
			title = "localhost"
		}
	}
	if request.Transport == "exec" {
		title = fmt.Sprintf("%s:%d", request.Hostname, request.Port)
	}
	s := Session{ID: id, Kind: "terminal", Owner: owner, Transport: request.Transport, HostID: request.HostID, Hostname: request.Hostname, Port: request.Port, Username: request.Username, KeyID: request.KeyID, ExecCommand: request.ExecCommand, Cols: request.Cols, Rows: request.Rows, Row: row, Col: col, State: "connecting", CreatedAt: now(), UpdatedAt: now(), Title: title, Persistent: originalAdmission == "" && request.AuthorizeFirstLaunch == nil, OriginalAdmission: originalAdmission}
	e := &entry{value: s, initialKeyPath: request.ResolvedKeyPath, authorizeFirstLaunch: request.AuthorizeFirstLaunch}
	beforeAdmission = false
	b.entries[id] = e
	b.order = append(b.order, id)
	initial := request.InitialCommand
	if initial == "" {
		initial = templates.Command(request.TemplateID)
	}
	// A failed launch is a created session in state=error, matching the browser's
	// reconnect flow. The transient password is never copied into session state.
	durableLocal := ordinaryLocal(e.value)
	if durableLocal {
		// The durable provider outlives a viewer Close. Bank its recovery key
		// before launch so a failed post-launch save cannot orphan its job.
		if b.localOwners && b.localOwnerScope == "" {
			delete(b.entries, id)
			b.order = b.order[:len(b.order)-1]
			return Session{}, invalid("the Windows execution host/account cannot be verified; no local job was started")
		}
		key, keyErr := recovery.NewInstance()
		if keyErr != nil {
			delete(b.entries, id)
			b.order = b.order[:len(b.order)-1]
			return Session{}, keyErr
		}
		e.value.RecoveryKey = key
		if b.localOwners {
			e.value.LocalScope = b.localOwnerScope
			e.value.LocalOwnerManaged, e.value.LocalOwnerAvailable = true, true
		}
		if err := b.persistLocked(); err != nil {
			delete(b.entries, id)
			b.order = b.order[:len(b.order)-1]
			return Session{}, err
		}
	}
	_ = b.startLocked(e, request.Password, initial)
	if b.closed {
		return Session{}, ErrClosed
	}
	if b.entries[id] != e {
		return Session{}, ErrNotFound
	}
	if err := b.persistLocked(); err != nil {
		if durableLocal {
			// The pre-launch entry/key remains recoverable on disk. Keep its
			// live in-memory identity too; Close would only detach the viewer.
			return e.value.clone(), err
		}
		delete(b.entries, id)
		b.order = b.order[:len(b.order)-1]
		if e.run != nil {
			r := e.run
			e.run = nil
			r.stop()
			r.log.stop("create_failed")
			go r.process.Close()
		}
		return Session{}, err
	}
	b.audit(map[string]any{"type": "session_created", "session_id": id, "hostname": s.Hostname, "username": s.Username})
	b.emitLocked(e, "session.created", map[string]any{"state": e.value.State})
	return e.value.clone(), nil
}

func (b *Broker) startLocked(e *entry, password, initial string) error {
	return b.startWithTranscriptLocked(e, password, initial, nil)
}

func (b *Broker) startWithTranscriptLocked(e *entry, password, initial string, transcript *transcriptLog) error {
	if e.value.ManagedThread != "" {
		if e.authorizeFirstLaunch == nil {
			return ErrManagedAttachment
		}
		initial = ""
	}
	if e.launchDone != nil {
		return ErrRecoveryConflict
	}
	if e.value.HasSavedFields() {
		return b.startExternalTmuxLocked(e, password, "")
	}
	e.value.CoordinationActivity = nil
	e.value.CoordinationChannel = ""
	if e.value.LocalStop != nil {
		return ErrLocalStopRequired
	}
	if e.value.LocalOwnerManaged && e.value.LocalScope != "" && e.value.LocalScope != b.localOwnerScope {
		return invalid("this local terminal belongs to a different execution host/account; retain its logs and recover on the original host")
	}
	if b.localOwners && ordinaryLocal(e.value) {
		if b.localOwnerScope == "" {
			return invalid("the Windows execution host/account cannot be verified; retain this session for recovery")
		}
		e.value.LocalOwnerManaged, e.value.LocalOwnerAvailable = true, true
	}
	bankLegacyLocalKey := false
	if e.value.RecoveryKey == "" {
		key, err := recovery.NewInstance()
		if err != nil {
			return err
		}
		e.value.RecoveryKey = key
		bankLegacyLocalKey = ordinaryLocal(e.value) && !e.value.LocalOwnerManaged
	}
	prepareLocalOwner := e.value.LocalOwnerManaged && b.localOwners
	if prepareLocalOwner {
		e.value.LocalScope = b.localOwnerScope
	}
	if prepareLocalOwner || bankLegacyLocalKey {
		if err := b.persistLocked(); err != nil {
			if bankLegacyLocalKey {
				e.value.RecoveryKey = ""
			}
			e.value.State = "error"
			e.value.UpdatedAt = now()
			return err
		}
	}
	e.shellReady = false
	e.shellInstance = ""
	e.shellHelper, e.shellPlatform = "", ""
	e.historyRestored = false
	e.browserRequest = nil
	e.browserControlID = ""
	e.generation++
	e.value.State = "connecting"
	e.value.UpdatedAt = now()
	e.scrollback = ""
	e.scrollbackUnits = 0
	e.replayScreen = replayScreen{}
	if e.value.LocalOwnerManaged {
		// An uncertain attachment must not retain authority over an earlier
		// owner: the attempted launch may have discovered a replacement.
		e.value.LocalOwner = nil
	}
	authorizeFirstLaunch := e.authorizeFirstLaunch
	e.authorizeFirstLaunch = nil
	request := e.value.launchRequest()
	request.ResolvedKeyPath = e.initialKeyPath
	e.initialKeyPath = nil
	coordinationLaunch := b.coordinationLaunch
	launch := b.launch
	// Both coordination provisioning and native provider startup can perform
	// blocking I/O. Reserve this generation before releasing the broker lock.
	generation := e.generation
	done := make(chan struct{})
	e.launchDone = done
	b.workers.Add(1) // Shutdown also waits for unpublished launches.
	defer func() {
		e.launchDone = nil
		close(done)
		b.workers.Done()
	}()
	b.mu.Unlock()
	var access *terminal.CoordinationAccess
	var provisionErr error
	if coordinationLaunch != nil {
		access, provisionErr = b.provisionCoordinationLaunch(e, generation, coordinationLaunch)
	}
	b.mu.Lock()
	// Deletion/shutdown during provisioning must not start a late provider.
	if b.closed {
		return ErrClosed
	}
	if b.entries[e.value.ID] != e || e.generation != generation {
		return ErrRecoveryConflict
	}
	if e.value.Agent() {
		if _, denied := b.agents.Access(e.value.AgentID); denied != nil {
			e.value.State = "error"
			e.value.UpdatedAt = now()
			return denied
		}
	}
	if provisionErr != nil {
		b.logger.Warn("session coordination interface unavailable", "session_id", e.value.ID, "error", provisionErr)
	} else {
		request.Coordination = access
	}
	if authorizeFirstLaunch != nil {
		b.mu.Unlock()
		denied := authorizeFirstLaunch()
		b.mu.Lock()
		if denied != nil {
			e.value.State = "error"
			e.value.UpdatedAt = now()
			if e.value.ManagedThread != "" {
				return ErrManagedAttachment
			}
			return invalid("saved SSH authority changed before launch")
		}
		if b.closed || b.entries[e.value.ID] != e || e.generation != generation {
			return ErrRecoveryConflict
		}
	}
	b.mu.Unlock()
	p, err := launch(request, password)
	b.mu.Lock()
	if b.closed || b.entries[e.value.ID] != e || e.generation != generation {
		// A late provider cannot resurrect a deleted or closed session.
		b.mu.Unlock()
		if p != nil {
			_ = p.Close()
		}
		b.mu.Lock()
		if b.closed {
			return ErrClosed
		}
		return ErrRecoveryConflict
	}
	if err == nil && e.value.Agent() {
		if _, denied := b.agents.Access(e.value.AgentID); denied != nil {
			b.mu.Unlock()
			_ = p.Close()
			b.mu.Lock()
			return denied
		}
	}
	if err != nil {
		b.logger.Warn("terminal launch failed", "session_id", e.value.ID, "error", err)
		e.launchDone = nil // Failed launch ended; fallback may reserve a new generation.
		if attempted, fallbackErr := b.fallbackLocked(e, password, initial); attempted {
			return fallbackErr
		}
		e.value.State = "error"
		e.value.UpdatedAt = now()
		return err
	}
	// A scoped first launch stays nonpersistent through preparation and approval,
	// so a checkpoint or crash cannot replay an unconfirmed connection attempt.
	if authorizeFirstLaunch != nil && e.value.OriginalAdmission == "" && e.value.ManagedThread == "" {
		e.value.Persistent = true
	}
	b.installProcessLocked(e, p, request, initial, transcript)
	return nil
}

func (b *Broker) installProcessLocked(e *entry, p process, request terminal.LaunchRequest, initial string, transcript *transcriptLog) {
	if e.value.LocalOwnerManaged {
		if source, ok := p.(interface {
			LocalOwnerTarget() *terminal.LocalOwnerTarget
		}); ok {
			if target := source.LocalOwnerTarget(); target != nil && target.Session == e.value.ID && target.Scope == b.localOwnerScope {
				e.value.LocalOwner = target
			}
		}
	}
	// A viewer may resize while provider startup is outside the lock. Apply
	// that saved geometry before publishing the process as the current run.
	if request.Cols != e.value.Cols || request.Rows != e.value.Rows {
		_ = p.Resize(e.value.Cols, e.value.Rows)
	}
	renderer, token := "", ""
	if source, ok := p.(interface{ SnapshotProfile() (string, string) }); ok {
		renderer, token = source.SnapshotProfile()
	}
	b.setSnapshotProfileLocked(e, renderer, token)
	if source, ok := p.(interface{ BrowserOnServer() bool }); ok {
		e.value.BrowserLocal = source.BrowserOnServer()
	}
	r := &run{inputNonce: rand.Text(), process: p, log: transcript, initial: initial, first: true, input: make(chan terminalInput, 256), inputGate: make(chan struct{}, 1), stopped: make(chan struct{}), generation: e.generation, replayUntil: time.Now().Add(1500 * time.Millisecond)}
	inputProvider, _ := p.(interface{ InputAfterOutput() bool })
	if e.value.HasSavedFields() || inputProvider != nil && inputProvider.InputAfterOutput() {
		// Local and validated external tmux attach can discard input while
		// configuring the PTY. Keep it in this run's bounded queue until actual
		// terminal output, without replay on a later run. Other providers may
		// legitimately wait for input silently.
		r.inputReady = make(chan struct{})
	}
	e.run = r
	b.resetProgramStatusLocked(e)
	logging := b.loggingEnabledLocked()
	if e.value.TranscriptEnabled != nil {
		logging = *e.value.TranscriptEnabled
	}
	if logging {
		b.openTranscriptLocked(e, r)
	}
	b.broadcastLocked(e, b.transcriptEventLocked(e))
	b.workers.Add(2)
	go b.read(e.value.ID, r)
	go b.writeInput(r)
}

// Fall back once per session: the persisted transport becomes SSH, so restore
// and reconnect cannot loop back into a broken Mosh launch. Passwords remain
// confined to the synchronous launch; asynchronous fallback can prompt in SSH.
func (b *Broker) fallbackLocked(e *entry, password, initial string) (bool, error) {
	if e.value.Transport != "mosh" {
		return false, nil
	}
	var app config.Document
	if err := b.store.ReadConfig("app.yaml", &app); err != nil || config.AsObject(app.App["transport"])["ssh_fallback"] == false {
		return false, nil
	}
	previous := e.scrollback
	previousScreen := e.replayScreen
	e.value.Transport = "ssh"
	b.logger.Info("Mosh connection failed; falling back to SSH", "session_id", e.value.ID)
	err := b.startLocked(e, password, initial)
	message := "\r\n[WebMux: Mosh could not connect; falling back to SSH.]\r\n"
	e.scrollback, e.scrollbackUnits = previous, utf16Units(previous)
	e.replayScreen = previousScreen
	e.appendReplay(message)
	if e.run != nil && e.run.log != nil {
		if logErr := e.run.log.append(message); logErr != nil {
			b.transcriptErrorLocked(e.value.ID, e.run, e.run.log, logErr)
		}
	}
	b.broadcastLocked(e, Event{"type": "output", "session_id": e.value.ID, "data": message})
	b.broadcastLocked(e, Event{"type": "status", "session_id": e.value.ID, "state": e.value.State, "transport": "ssh", "message": "Mosh failed; using SSH"})
	if err != nil {
		b.logger.Warn("SSH fallback launch failed", "session_id", e.value.ID, "error", err)
	}
	return true, err
}

func (b *Broker) Reconnect(owner, id, password string, externalSelection ...string) (Session, error) {
	return b.reconnect(owner, id, password, false, nil, externalSelection...)
}

func (b *Broker) ReconnectInactive(owner, id string, invalidateHandoff func()) (Session, error) {
	return b.reconnect(owner, id, "", true, invalidateHandoff)
}

func (b *Broker) reconnect(owner, id, password string, onlyIfInactive bool, invalidateHandoff func(), externalSelection ...string) (Session, error) {
	b.agentMu.Lock()
	defer b.agentMu.Unlock()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return Session{}, ErrClosed
	}
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return Session{}, err
	}
	if e.value.ManagedThread != "" {
		b.mu.Unlock()
		return Session{}, ErrManagedAttachment
	}
	if e.value.LocalStop != nil {
		b.mu.Unlock()
		return Session{}, ErrLocalStopRequired
	}
	if onlyIfInactive && e.run != nil {
		value := e.value.clone()
		b.mu.Unlock()
		return value, nil
	}
	if e.value.HasSavedFields() {
		selection := ""
		if len(externalSelection) == 1 {
			selection = externalSelection[0]
		}
		err := b.startExternalTmuxLocked(e, password, selection)
		if err == nil && invalidateHandoff != nil {
			invalidateHandoff()
		}
		value := e.value.clone()
		b.mu.Unlock()
		return value, err
	}
	if e.value.Agent() {
		if _, err := b.agents.Access(e.value.AgentID); err != nil {
			b.mu.Unlock()
			return Session{}, err
		}
	}
	if invalidateHandoff != nil {
		invalidateHandoff()
	}
	old := e.run
	e.run = nil
	if old != nil {
		old.stop()
		old.log.stop("reconnect")
	}
	// Invalidate under the lock, but terminate outside it: ConPTY close may
	// drain output which needs this same lock to finish.
	b.mu.Unlock()
	if old != nil {
		_ = old.process.Close()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return Session{}, ErrClosed
	}
	current, err := b.ownedLocked(owner, id)
	if err != nil {
		return Session{}, err
	}
	if current != e || e.run != nil {
		return e.value.clone(), nil
	}
	if e.value.Agent() {
		if _, err := b.agents.Access(e.value.AgentID); err != nil {
			return Session{}, err
		}
	}
	err = b.startLocked(e, password, "")
	if b.closed {
		return Session{}, ErrClosed
	}
	if b.entries[id] != e {
		return Session{}, ErrNotFound
	}
	if err == nil {
		b.markAttachReadyLocked(e)
	}
	if persistErr := b.persistLocked(); persistErr != nil {
		return Session{}, persistErr
	}
	return e.value.clone(), err
}

func (b *Broker) Patch(owner, id string, patch Patch) (Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return Session{}, ErrClosed
	}
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return Session{}, err
	}
	old := e.value
	switch {
	case patch.HostID != nil:
		if e.value.Transport != "ssh" || *patch.HostID == "" {
			return Session{}, invalid("only SSH sessions can be associated with a saved host")
		}
		e.value.HostID = *patch.HostID
	case patch.Minimized != nil:
		e.value.Minimized = *patch.Minimized
	case patch.ProjectLabel != nil:
		label := strings.TrimSpace(*patch.ProjectLabel)
		if !utf8.ValidString(label) || len(utf16.Encode([]rune(label))) > 128 || strings.ContainsFunc(label, unicode.IsControl) {
			return Session{}, invalid("project label must be at most 128 characters without control characters")
		}
		e.value.ProjectLabel = label
	case patch.Title != nil:
		title := config.TrimSpace(*patch.Title)
		if len(utf16.Encode([]rune(title))) < 1 || len(utf16.Encode([]rune(title))) > 128 {
			return Session{}, invalid("title must be 1-128 characters")
		}
		e.value.Title = title
	default:
		if patch.Row == nil || patch.Col == nil {
			return Session{}, invalid("row and col are required")
		}
		if e.value.Agent() {
			return Session{}, invalid("Agent workspace sessions cannot be moved")
		}
		limits, err := loadLimits(b.store)
		if err != nil {
			return Session{}, err
		}
		if err = limits.validate(*patch.Row, *patch.Col); err != nil {
			return Session{}, err
		}
		e.value.Row, e.value.Col = *patch.Row, *patch.Col
	}
	e.value.UpdatedAt = now()
	if err := b.persistLocked(); err != nil {
		e.value = old
		return Session{}, err
	}
	return e.value.clone(), nil
}

type deleteSource string

const (
	deleteRequested            deleteSource = "request"
	deleteWindowRequested      deleteSource = "window_close"
	deleteAgentAccessRevoked   deleteSource = "agent_access_revoked"
	deleteDuplicateAgentAttach deleteSource = "duplicate_agent_attach"
	deleteSlaveReset           deleteSource = "slave_reset"
)

// Keep enough attribution for incident investigation without retaining a
// deleted session's recovery key, terminal history, or launch parameters.
const maxRecentSessionDeletions = 128

type sessionDeletion struct {
	SessionID string       `yaml:"session_id"`
	Source    deleteSource `yaml:"source"`
	DeletedAt string       `yaml:"deleted_at"`
}

func (b *Broker) Delete(owner, id string) error {
	return b.deleteSession(owner, id, deleteRequested, 1000, "Session deleted")
}

// DeleteWindow keeps the registration for a persistent local terminal or a
// terminal awaiting recovery, even if the browser has stale session data.
func (b *Broker) DeleteWindow(owner, id string) error {
	return b.deleteSession(owner, id, deleteWindowRequested, 1000, "Session deleted")
}

func (b *Broker) deleteSession(owner, id string, source deleteSource, code int, reason string) error {
	started := time.Now()
	b.mu.Lock()
	locked := time.Now()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return err
	}
	if source == deleteWindowRequested {
		state := e.value.Recovery
		r := e.run
		if (state != nil && (state.Pending || state.Disposition == "waiting" || state.Disposition == "native-recovery-failed")) ||
			(r != nil && (r.restarting.Load() || (r.recoveryControl != nil && r.recoveryControl.Mode == "waiting"))) {
			b.mu.Unlock()
			return ErrRecoveryWaiting
		}
		if ordinaryLocal(e.value) && e.value.Persistent {
			b.mu.Unlock()
			return ErrWindowKeepsSession
		}
	}
	// A local launch can create a durable provider before publishing its
	// attaching process. Closing that late client would leave no saved owner.
	if ordinaryLocal(e.value) && e.launchDone != nil {
		b.mu.Unlock()
		return fmt.Errorf("%w: the local terminal is still starting", ErrRecoveryConflict)
	}
	if b.unixUnverifiedStopLocked(e) {
		// No verified Stop exists on this host. Closing the tmux client would
		// leave the native pane running with no registration (refs #1563), so
		// remove the row only after the provider's absence is confirmed.
		if e.run != nil {
			b.mu.Unlock()
			return ErrLocalStopUnverified
		}
		generation := e.generation
		b.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		live, probeErr := b.unixProviderLive(ctx, id)
		cancel()
		if probeErr != nil {
			return fmt.Errorf("%w: %s", ErrLocalStopUnverified, probeErr)
		}
		if live {
			return ErrLocalStopUnverified
		}
		b.mu.Lock()
		if b.closed {
			b.mu.Unlock()
			return ErrClosed
		}
		current, err := b.ownedLocked(owner, id)
		if err != nil {
			b.mu.Unlock()
			return err
		}
		if current != e || e.generation != generation || e.run != nil || e.launchDone != nil {
			b.mu.Unlock()
			return ErrRecoveryConflict
		}
	}
	if ordinaryLocal(e.value) && !e.value.LocalOwnerManaged &&
		(b.linuxLocalRPC != nil || e.value.LocalStop != nil && e.value.LocalStop.LinuxSelection != "") &&
		(e.value.LocalStop == nil || e.value.LocalStop.LinuxSelection == "" || e.value.LocalStop.Outcome != "stopped") {
		b.mu.Unlock()
		return ErrLocalStopRequired
	}
	if ordinaryLocal(e.value) && e.value.LocalOwnerManaged && (e.value.LocalStop == nil || e.value.LocalStop.Outcome != "stopped" || e.value.LocalOwner == nil || e.value.LocalStop.Target != *e.value.LocalOwner) {
		b.mu.Unlock()
		return ErrLocalStopRequired
	}
	oldOrder := append([]string{}, b.order...)
	oldPositions := map[*entry][2]int{}
	previousDeletions := b.recentDeletions
	deletion := sessionDeletion{SessionID: id, Source: source, DeletedAt: now()}
	start := max(0, len(previousDeletions)-maxRecentSessionDeletions+1)
	b.recentDeletions = append(slices.Clone(previousDeletions[start:]), deletion)
	delete(b.entries, id)
	b.order = slices.DeleteFunc(b.order, func(value string) bool { return value == id })
	if !e.value.Agent() {
		items := b.ownerEntriesLocked(owner)
		for _, item := range items {
			oldPositions[item] = [2]int{item.value.Row, item.value.Col}
		}
		compact(items)
	}
	persistStarted := time.Now()
	if err := b.persistLocked(); err != nil {
		b.entries[id] = e
		b.order = oldOrder
		b.recentDeletions = previousDeletions
		for item, pos := range oldPositions {
			item.value.Row, item.value.Col = pos[0], pos[1]
		}
		// A failed disk write must not keep a revoked agent process accessible.
		// Retain its saved record for a later cleanup retry, but revoke viewers
		// and the process immediately.
		if code == 1008 {
			r := e.run
			e.run = nil
			b.closeViewersLocked(e, code, reason)
			e.value.State = "disconnected"
			e.value.UpdatedAt = now()
			b.emitLocked(e, "session.disconnected", map[string]any{"state": "disconnected", "reason": "revoked"})
			if r != nil {
				r.stop()
				r.log.stop("deleted")
			}
			b.mu.Unlock()
			if r != nil {
				_ = r.process.Close()
			}
			return err
		}
		b.mu.Unlock()
		return err
	}
	persisted := time.Now()
	r := e.run
	e.run = nil
	b.closeViewersLocked(e, code, reason)
	if r != nil {
		r.stop()
		r.log.stop("deleted")
	}
	auditStarted := time.Now()
	b.audit(map[string]any{"type": "session_deleted", "session_id": id, "source": source})
	audited := time.Now()
	b.emitLocked(e, "session.deleted", map[string]any{})
	b.mu.Unlock()
	published := time.Now()
	if r != nil {
		_ = r.process.Close()
	}
	b.logger.Debug("session deletion phases",
		"lock_wait_ns", locked.Sub(started).Nanoseconds(),
		"prepare_ns", persistStarted.Sub(locked).Nanoseconds(),
		"persist_ns", persisted.Sub(persistStarted).Nanoseconds(),
		"viewer_stop_ns", auditStarted.Sub(persisted).Nanoseconds(),
		"audit_ns", audited.Sub(auditStarted).Nanoseconds(),
		"publish_ns", published.Sub(audited).Nanoseconds(),
		"process_close_ns", time.Since(published).Nanoseconds(),
		"had_process", r != nil)
	return nil
}

func (b *Broker) Input(owner, id, data string) error {
	return b.input(owner, id, data, false, nil, "")
}

// InputIfConnected reports stopped sessions rather than silently dropping a
// message when the provider exits between discovery and queue admission.
func (b *Broker) InputIfConnected(owner, id, data string) error {
	return b.input(owner, id, data, true, nil, "")
}
func (b *Broker) InputAtGeneration(owner, id, data string, generation uint64) error {
	return b.input(owner, id, data, true, &generation, "")
}

// InputAtTarget binds asynchronous input to the run and pane epoch observed
// before the operation started.
func (b *Broker) InputAtTarget(owner, id, data, target string, generation *uint64) error {
	return b.input(owner, id, data, true, generation, target)
}

func (b *Broker) input(owner, id, data string, requireConnected bool, expected *uint64, target string) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	e, err := b.ownedLocked(owner, id)
	if err == nil && expected != nil && e.generation != *expected {
		err = ErrRecoveryConflict
	}
	if err == nil && e.value.LocalStop != nil {
		err = ErrLocalStopRequired
	}
	var current *run
	var epoch uint64
	if err == nil && e.run != nil {
		current = e.run
		epoch = current.inputEpoch.Load()
		if target != "" && target != inputTarget(current.inputNonce, epoch) {
			err = ErrInputTargetChanged
		}
		if err == nil && current.restarting.Load() {
			err = ErrRecoveryWaiting
		}
		if err == nil && current.recoveryControl != nil && current.recoveryControl.Mode == "waiting" {
			err = ErrRecoveryWaiting
		}
	}
	b.mu.Unlock()
	if err != nil {
		return err
	}
	if current == nil {
		if requireConnected {
			return ErrClosed
		}
		return nil
	}
	select {
	case <-current.stopped:
		return ErrClosed
	default:
	}
	size := int64(len(data))
	if current.inputBytes.Add(size) > 2<<20 {
		current.inputBytes.Add(-size)
		return ErrInputBusy
	}
	select {
	case current.input <- terminalInput{data: data, epoch: epoch}:
		b.mu.Lock()
		if e := b.entries[id]; !b.closed && e != nil && e.run == current {
			b.recordAgentActivityLocked(e, current, true)
		}
		b.mu.Unlock()
		return nil
	case <-current.stopped:
		current.inputBytes.Add(-size)
		return ErrClosed
	default:
		current.inputBytes.Add(-size)
		return ErrInputBusy
	}
}

var ErrInputBusy = errors.New("terminal input queue is full")
var ErrInputTargetChanged = errors.New("File delivered, but the terminal changed. Paste the displayed path manually.")
var ErrWindowKeepsSession = errors.New("Close this window and keep its local terminal in Sessions.")
var ErrRecoveryWaiting = errors.New("This terminal is waiting for recovery. Click Recover.")

func (b *Broker) writeInput(r *run) {
	defer b.workers.Done()
	if r.inputReady != nil {
		// Drain the existing bounded channel while startup waits. A fast stream of
		// single-character frames must not fill its slots before tmux is ready.
		// These bytes stay charged to the same inputBytes budget until written.
		var pending strings.Builder
		var epoch uint64
	waiting:
		for {
			select {
			case <-r.stopped:
				return
			case data := <-r.input:
				if data.epoch != r.inputEpoch.Load() {
					r.inputBytes.Add(-int64(len(data.data)))
					continue
				}
				if pending.Len() != 0 && epoch != data.epoch {
					r.inputBytes.Add(-int64(pending.Len()))
					pending.Reset()
				}
				epoch = data.epoch
				pending.WriteString(data.data)
			case <-r.inputReady:
				if pending.Len() != 0 && !b.writeQueuedInput(r, terminalInput{data: pending.String(), epoch: epoch}) {
					return
				}
				break waiting
			}
		}
	}
	for {
		select {
		case <-r.stopped:
			return
		default:
		}
		select {
		case <-r.stopped:
			return
		case data := <-r.input:
			if !b.writeQueuedInput(r, data) {
				return
			}
		}
	}
}

func (b *Broker) writeQueuedInput(r *run, data terminalInput) bool {
	r.inputBytes.Add(-int64(len(data.data)))
	select {
	case r.inputGate <- struct{}{}:
	case <-r.stopped:
		return false
	}
	var err error
	if !r.restarting.Load() && data.epoch == r.inputEpoch.Load() {
		_, err = r.process.Write([]byte(data.data))
	}
	<-r.inputGate
	return err == nil
}
func (b *Broker) Resize(owner, id string, cols, rows int) error {
	return b.resize(owner, id, cols, rows, nil)
}
func (b *Broker) ResizeAtGeneration(owner, id string, cols, rows int, generation uint64) error {
	return b.resize(owner, id, cols, rows, &generation)
}
func (b *Broker) resize(owner, id string, cols, rows int, expected *uint64) error {
	if cols < 1 || cols > 500 || rows < 1 || rows > 200 {
		return invalid("invalid terminal size")
	}
	// Serialize provider calls as well as metadata so concurrent viewers cannot
	// leave the PTY at an older size than the last broadcast geometry.
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	b.mu.Unlock()
	if err != nil {
		return err
	}
	e.resizeOperation.Lock()
	defer e.resizeOperation.Unlock()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	e, err = b.ownedLocked(owner, id)
	if err == nil && expected != nil && e.generation != *expected {
		err = ErrRecoveryConflict
	}
	var p process
	if err == nil {
		e.value.Cols, e.value.Rows = cols, rows
		e.value.UpdatedAt = now()
		// This event precedes output caused by SIGWINCH in every viewer queue.
		b.broadcastLocked(e, Event{"type": "resize", "session_id": id, "cols": cols, "rows": rows})
		if e.run != nil {
			p = e.run.process
		}
	}
	b.mu.Unlock()
	if err != nil {
		return err
	}
	if p != nil {
		return p.Resize(cols, rows)
	}
	return nil
}

func (b *Broker) read(id string, r *run) {
	defer b.workers.Done()
	defer r.process.Close()
	buffer := make([]byte, 32*1024)
	pending := []byte{}
	for {
		n, err := r.process.Read(buffer)
		pending = append(pending, buffer[:n]...)
		var output strings.Builder
		for len(pending) > 0 && (err != nil || utf8.FullRune(pending)) {
			value, size := utf8.DecodeRune(pending)
			output.WriteRune(value)
			pending = pending[size:]
		}
		if output.Len() > 0 {
			b.output(id, r, output.String())
		}
		if err != nil {
			break
		}
	}
	exit := r.process.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[id]
	if b.closed || e == nil || e.run != r {
		return
	}
	e.run = nil
	r.stop()
	r.log.stop("process_exit")
	b.resetProgramStatusLocked(e)
	// Mosh's client enters the alternate screen before its UDP handshake.
	// On timeout it prints this explicit failure after leaving that screen.
	// Do not replace a successfully established session on logout or loss of
	// connectivity: Mosh owns roaming/recovery after its initial handshake.
	if (exit.Code != 0 || exit.Err != nil) && (!r.moshScreen || r.moshFailed) {
		if attempted, _ := b.fallbackLocked(e, "", ""); attempted {
			if err := b.persistLocked(); err != nil {
				b.logger.Error("save SSH fallback", "error", err)
			}
			return
		}
	}
	e.value.State = "disconnected"
	e.value.UpdatedAt = now()
	// A successful client wait needs explicit evidence from the owned shell.
	clientExit := exit.ClientOnly || e.value.Agent() || e.value.HasSavedFields()
	success := exit.Code == 0 && exit.Err == nil && (!clientExit || r.shellExitEvidence)
	if success {
		e.value.Minimized = true
	}
	if err := b.persistLocked(); err != nil {
		b.logger.Error("save terminal exit", "error", err)
	}
	message := fmt.Sprintf("Process exited with code %d", exit.Code)
	if exit.Err != nil || clientExit && !success {
		message = "Terminal disconnected"
	}
	b.broadcastLocked(e, Event{"type": "status", "session_id": id, "state": "disconnected", "message": message, "transcript_enabled": false, "minimized": e.value.Minimized})
	b.audit(map[string]any{"type": "session_exited", "session_id": id, "exit_code": exit.Code})
	b.emitLocked(e, "session.exited", map[string]any{"state": "disconnected", "exit_code": exit.Code})
}
func (b *Broker) output(id string, r *run, data string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[id]
	if b.closed || e == nil || e.run != r {
		return
	}
	if e.value.Transport == "mosh" {
		// Keep enough overlap to recognize diagnostics split across PTY reads,
		// without retaining an unbounded second copy of terminal output.
		r.moshOutput += data
		r.moshScreen = r.moshScreen || strings.Contains(r.moshOutput, "\x1b[?1049h")
		r.moshFailed = r.moshFailed || strings.Contains(r.moshOutput, "mosh did not make a successful connection")
		if len(r.moshOutput) > 256 {
			r.moshOutput = r.moshOutput[len(r.moshOutput)-256:]
		}
	}
	var recoveryEvents []recovery.Event
	data, recoveryEvents = r.recoveryDecoder.Feed(data)
	for _, event := range recoveryEvents {
		b.recoveryEventLocked(e, r, event)
	}
	var clipboard []terminalclipboard.Request
	data, clipboard = r.clipboardDecoder.Feed(data)
	for _, request := range clipboard {
		// Deliver only to the active viewer. Never retain requests for reconnect.
		value := Event{"type": "clipboard", "session_id": id, "data": request.Text}
		if request.Read {
			viewer := e.viewers[e.focus]
			if viewer == nil || (r.clipboardRead != nil && time.Now().Before(r.clipboardRead.expires)) {
				continue
			}
			requestID, err := uuid()
			if err != nil {
				continue
			}
			r.clipboardRead = &clipboardRead{id: requestID, viewer: viewer.ID, selection: request.Selection, expires: time.Now().Add(5 * time.Second)}
			viewer.send(Event{"type": "clipboard_read", "session_id": id, "request_id": requestID})
			continue
		}
		if viewer := e.viewers[e.focus]; viewer != nil {
			viewer.send(value)
		} else {
			for _, viewer := range e.viewers {
				viewer.send(value)
				break
			}
		}
	}
	var urls []string
	data, urls = r.browserDecoder.Feed(data)
	for _, url := range urls {
		requestID, err := uuid()
		if err != nil {
			continue
		}
		e.browserControlID = ""
		b.publishBrowserRequestLocked(e, requestID, url, time.Now().Add(5*time.Minute))
	}
	if r.log != nil {
		if err := r.log.append(data); err != nil {
			b.transcriptErrorLocked(id, r, r.log, err)
		}
	}
	// A signed provider packet can arrive before tmux configures its PTY.
	// Protocol-only output must not release the early-input queue.
	if data != "" && r.inputReady != nil && !r.inputDisplaySeen {
		r.inputDisplaySeen = true
		if r.awaitInitialShell {
			// Login profiles can ask for interactive input before their first
			// prompt. Give the signed shell hook a head start without making
			// those profiles unusable.
			time.AfterFunc(2*time.Second, func() {
				select {
				case <-r.stopped:
				default:
					r.releaseStartupInput()
				}
			})
		} else {
			r.releaseStartupInput()
		}
	}
	b.programStatusLocked(e, r, data)
	b.markConnectedLocked(id, e, r)
	e.appendReplay(data)
	b.broadcastLocked(e, Event{"type": "output", "session_id": id, "data": data})
	b.recordAgentActivityLocked(e, r, false)
}

// markConnectedLocked sends the viewer reset before any initial replay output.
func (b *Broker) markConnectedLocked(id string, e *entry, r *run) {
	if r.first {
		r.first = false
		e.value.State = "connected"
		e.value.UpdatedAt = now()
		b.emitLocked(e, "session.connected", map[string]any{"state": "connected"})
		status := Event{"type": "status", "session_id": id, "state": "connected", "input_target": inputTarget(r.inputNonce, r.inputEpoch.Load())}
		e.snapshotMetadata(status)
		b.broadcastLocked(e, status)
		if r.initial != "" {
			r.timer = time.AfterFunc(800*time.Millisecond, func() {
				b.mu.Lock()
				e := b.entries[id]
				valid := !b.closed && e != nil && e.run == r
				b.mu.Unlock()
				if valid {
					_, _ = r.process.Write([]byte(r.initial + "\r"))
				}
			})
		}
		if err := b.persistLocked(); err != nil {
			b.logger.Error("save terminal connection", "error", err)
		}
	}
}

// appendScrollback tracks UTF-16 length so each output chunk scans only the
// new text and discarded prefix, rather than the entire retained 64 KiB.
func appendScrollback(previous string, units int, data string) (string, int) {
	value := previous + data
	units += utf16Units(data)
	if units <= 64*1024 {
		return value, units
	}
	start := 0
	for units > 64*1024 {
		r, size := utf8.DecodeRuneInString(value[start:])
		width := 1
		if r > 0xffff {
			width = 2
		}
		units -= width
		start += size
	}
	value = value[start:]
	if newline := strings.IndexByte(value, '\n'); newline >= 0 {
		prefixUnits := utf16Units(value[:newline])
		if prefixUnits < 4096 {
			value = value[newline+1:]
			units -= prefixUnits + 1
		}
	}
	return value, units
}
func utf16Units(value string) int {
	units := 0
	for _, r := range value {
		units++
		if r > 0xffff {
			units++
		}
	}
	return units
}

func (b *Broker) persistLocked() error {
	b.noteProviderSessionsLocked()
	sessions := make([]Session, 0, len(b.order))
	tiles := []map[string]any{}
	for _, id := range b.order {
		s := b.entries[id].value
		sessions = append(sessions, s)
		if !s.Agent() {
			tiles = append(tiles, map[string]any{"session_id": s.ID, "row": s.Row, "col": s.Col})
		}
	}
	if err := b.store.WriteSessions(document{Sessions: sessions, Lifecycle: b.lifecycleLocked(), RecentDeletions: b.recentDeletions}); err != nil {
		return err
	}
	// Layout is a derived view. A missing layout file must not lose sessions;
	// every later session persistence repairs tiles without dropping UI metadata.
	err := storage.UpdateConfig[config.Object](b.store, "layout.yaml", func(doc *config.Object) error {
		layout, ok := (*doc)["layout"].(map[string]any)
		if !ok {
			return errors.New("layout is missing")
		}
		layout["tiles"] = tiles
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		b.logger.Warn("update session layout", "error", err)
	}
	return nil
}
func (b *Broker) audit(event map[string]any) {
	if err := b.store.AppendEvent(event); err != nil {
		b.logger.Warn("write session audit event", "error", err)
	}
}

// SSHControlPath identifies this backend's private multiplexed connection.
func (b *Broker) SSHControlPath(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := b.entries[id]; e != nil && e.run != nil {
		if p, ok := e.run.process.(interface{ SSHControlPath() string }); ok && p.SSHControlPath() != "" {
			return p.SSHControlPath()
		}
	}
	return terminal.SSHControlPath(b.controlDir, id)
}

func (b *Broker) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		b.workers.Wait()
		return nil
	}
	b.closed = true
	b.CloseEventStreams()
	close(b.policyStop)
	var processes []process
	for _, e := range b.entries {
		b.closeViewersLocked(e, 1001, "Server shutting down")
		if e.run != nil {
			e.run.stop()
			e.run.log.stop("shutdown")
			processes = append(processes, e.run.process)
			e.run = nil
		}
		if e.value.State == "connected" || e.value.State == "connecting" {
			e.value.State = "disconnected"
			e.value.UpdatedAt = now()
		}
	}
	err := b.persistLocked()
	b.mu.Unlock()
	for _, p := range processes {
		_ = p.Close()
	}
	b.workers.Wait()
	if b.controlDir != "" {
		err = errors.Join(err, os.RemoveAll(b.controlDir))
	}
	return err
}

// WithCoordinationSnapshot linearizes coordination admission against session
// mutations. The callback may persist coordination state, but must not call the
// broker or perform network/provider/repository subprocess work.
func (b *Broker) WithCoordinationSnapshot(fn func([]Session) error) error {
	return b.withCoordinationSnapshot(fn, nil)
}

// CoordinationSnapshotTiming separates waiting for serialized admission from
// copying the broker inventory after the lock is acquired.
type CoordinationSnapshotTiming struct {
	LockWait time.Duration
	Clone    time.Duration
}

func (b *Broker) WithCoordinationSnapshotTiming(fn func([]Session) error) (CoordinationSnapshotTiming, error) {
	var timing CoordinationSnapshotTiming
	err := b.withCoordinationSnapshot(fn, &timing)
	return timing, err
}

func (b *Broker) withCoordinationSnapshot(fn func([]Session) error, timing *CoordinationSnapshotTiming) error {
	var started, acquired time.Time
	if timing != nil {
		started = time.Now()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if timing != nil {
		acquired = time.Now()
		timing.LockWait = acquired.Sub(started)
	}
	if b.closed {
		return ErrClosed
	}
	all := b.coordinationSnapshotLocked()
	if timing != nil {
		timing.Clone = time.Since(acquired)
	}
	return fn(all)
}
func (b *Broker) coordinationSnapshotLocked() []Session {
	out := make([]Session, 0, len(b.order))
	for _, id := range b.order {
		value := b.entries[id].value.clone()
		if run := b.entries[id].run; run != nil {
			value.CoordinationRun = run.generation
		}
		value.CoordinationLive = b.entries[id].run != nil && (value.State == "connected" || value.State == "connecting")
		out = append(out, value)
	}
	return out
}
func (b *Broker) SetCoordinationLaunch(fn func([]Session, Session) (*terminal.CoordinationAccess, error)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.coordinationLaunch = fn
}
