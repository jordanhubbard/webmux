package session

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

type controlProcess struct {
	restartSelection string
	controlInstance  string
	nativeFailureID  string
	*fakeProcess
	mu             sync.Mutex
	key            string
	revision       uint64
	mode           string
	survived       bool
	actions        int
	lastKind       string
	lastTask       *recovery.TaskCheckpoint
	lastCheckpoint *recovery.Activity
	actionReceipt  *recovery.Event
	receiptFor     *recovery.ActionReceiptQuery
	actionError    string
	actionOutcome  string
	failPause      bool
	configuration  *recovery.NativeConfiguration
	nativeEvidence string
	task           *recovery.TaskCheckpoint
}

func TestOpenCodeRecoveryDispositionRequiresOutcomeForTheSameClaim(t *testing.T) {
	const action = "c5429c7e-63ad-4ca5-8752-cdc772ed8f59"
	const otherAction = "60af80cd-abf8-4569-ac6e-9ff8582a8397"
	for _, test := range []struct {
		name, control, intent, receipt, receiptID, want string
		pending                                         bool
	}{
		{"claim alone", "consumed", "consumed", "claimed", action, "continuing", false},
		{"refused after lost claim reply", "waiting", "uncertain", "refused", action, "manual-review", true},
		{"acknowledged", "active", "consumed", "confirmed", action, "resumed", false},
		{"lost wake reply", "active", "consumed", "uncertain", action, "execution-uncertain", false},
		{"worker exited without an outcome", "active", "consumed", "claimed", action, "execution-uncertain", false},
		{"other action", "active", "consumed", "confirmed", otherAction, "execution-uncertain", false},
		{"older helper", "active", "consumed", "", "", "execution-uncertain", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			b, _, _ := fixture(t)
			e := &entry{value: Session{ID: "open-code-claim", RecoveryKey: "test-key",
				Recovery: &recovery.State{Version: 1, Intent: &recovery.Intent{
					ID: action, Kind: recovery.OpenCodeContinuationEvent, Outcome: test.intent,
				}},
			}}
			r := &run{}
			host := recovery.HostState{Control: &recovery.Event{Kind: "control", Mode: test.control, Instance: "replacement-shell"}}
			if test.receipt != "" {
				host.OpenCodeContinuation = &recovery.Event{
					Kind: recovery.OpenCodeContinuationEvent, Instance: test.receiptID, Mode: test.receipt,
				}
			}
			events, err := recovery.SignedHostEvents(host, e.value.RecoveryKey)
			if err != nil {
				t.Fatal(err)
			}
			b.mu.Lock()
			b.applyRecoverySnapshotLocked(e, r, recovery.RPCResponse{Revision: 1, Events: events})
			b.mu.Unlock()
			state := e.value.Recovery
			if state.Disposition != test.want || state.Pending != test.pending || state.Intent.Outcome != "consumed" {
				t.Fatalf("got disposition %q pending %t outcome %q", state.Disposition, state.Pending, state.Intent.Outcome)
			}
		})
	}
}

func TestOpenCodeRecoveryDoesNotUseGenericConsumptionAsDelivery(t *testing.T) {
	b, _, _ := fixture(t)
	const action = "c5429c7e-63ad-4ca5-8752-cdc772ed8f59"
	const instance = "original-worker"
	e := &entry{value: Session{ID: "open-code-claim", RecoveryKey: "test-key",
		Recovery: &recovery.State{Version: 1, Intent: &recovery.Intent{
			ID: action, Kind: recovery.OpenCodeContinuationEvent, Outcome: "uncertain", WorkerInstance: instance,
		}},
	}}
	host := recovery.HostState{Control: &recovery.Event{Kind: "control", Mode: "active", Instance: instance}}
	events, err := recovery.SignedHostEvents(host, e.value.RecoveryKey)
	if err != nil {
		t.Fatal(err)
	}
	controlReceipt := recovery.Event{Kind: "control", Mode: recovery.ActionConsumedControl, SessionID: action, Instance: instance}
	packet, err := recovery.SignedPacket(controlReceipt, e.value.RecoveryKey)
	if err != nil {
		t.Fatal(err)
	}
	var decoder recovery.Decoder
	_, receipts := decoder.Feed(packet)
	if len(receipts) != 1 {
		t.Fatal("expected one signed host consumption receipt")
	}
	b.mu.Lock()
	b.applyRecoverySnapshotLocked(e, &run{}, recovery.RPCResponse{Revision: 1, Events: events, ActionReceipt: &receipts[0]})
	b.mu.Unlock()
	state := e.value.Recovery
	if state.Intent.Outcome != "uncertain" || state.Disposition != "execution-uncertain" {
		t.Fatalf("generic consumption changed OpenCode recovery: %+v", state)
	}
}

func (p *controlProcess) RecoveryRPC(_ context.Context, request recovery.RPCRequest) recovery.RPCResponse {
	p.mu.Lock()
	defer p.mu.Unlock()
	if request.Operation == "restart-preview" {
		return recovery.RPCResponse{Protocol: 1, RestartSelection: p.restartSelection}
	}
	if request.Operation == "action" || request.Operation == "restart" {
		p.actions++
		p.lastKind = request.Operation
		if request.Action != nil && request.Action.Kind != "" {
			p.lastKind = request.Action.Kind
			p.lastTask = request.Action.Task.Clone()
			p.lastCheckpoint = request.Action.Checkpoint
		}
		if p.actionError != "" {
			return recovery.RPCResponse{Protocol: 1, Error: p.actionError, Outcome: p.actionOutcome}
		}
		if request.Operation == "restart" {
			p.controlInstance = "replacement-shell"
		}
		p.mode = "consumed"
		p.revision++
		return recovery.RPCResponse{Protocol: 1, Outcome: "consumed"}
	}
	if request.Recording != nil && !*request.Recording && p.failPause {
		return recovery.RPCResponse{Protocol: 1, Error: "host unavailable"}
	}
	instance := p.controlInstance
	if instance == "" {
		instance = "waiting-worker"
	}
	response := recovery.RPCResponse{Protocol: 1, Revision: p.revision}
	if request.ReceiptFor != nil {
		p.receiptFor = request.ReceiptFor
		response.ActionReceipt = p.actionReceipt
	}
	if request.Recording != nil {
		response.Recording = *request.Recording
	}
	providerMode := "waiting"
	if p.survived && p.mode != "waiting" {
		providerMode = "ready"
	}
	for _, event := range []recovery.Event{
		{Kind: "provider", Mode: providerMode, Survived: p.survived, Helper: "/bin/webmux", Platform: "linux"},
		{Kind: "command", Instance: "prior-shell", Platform: "linux", Command: "codex", Cwd: "/workspace"},
		{Kind: "cli", Instance: "prior-shell", Platform: "linux", Cwd: "/workspace", CLI: "codex", Version: "0.167.0", SessionID: "cadc08a9-0d73-4b44-af10-084a60b44f5b", Configuration: p.configuration.Clone(), NativeEvidence: p.nativeEvidence},
		{Kind: "control", Mode: p.mode, Helper: "/bin/webmux", Platform: "linux", Instance: instance},
	} {
		packet, _ := recovery.SignedPacket(event, p.key)
		var decoder recovery.Decoder
		_, events := decoder.Feed(packet)
		response.Events = append(response.Events, events...)
	}
	if p.nativeFailureID != "" {
		packet, _ := recovery.SignedPacket(recovery.Event{Kind: "control", Mode: recovery.NativeRecoveryFailedControl, Instance: p.nativeFailureID}, p.key)
		var decoder recovery.Decoder
		_, events := decoder.Feed(packet)
		response.Events = append(events, response.Events...)
	}
	if p.task != nil {
		packet, _ := recovery.SignedPacket(recovery.Event{Kind: "task", Task: p.task.Clone()}, p.key)
		var decoder recovery.Decoder
		_, events := decoder.Feed(packet)
		response.Events = append(response.Events, events...)
	}
	return response
}

// Lifecycle tests use a signed synthetic unfinished task as well as their
// original process identity. This is fixture evidence, not native acceptance.
func syntheticUnfinishedTask(t *testing.T) *recovery.TaskCheckpoint {
	t.Helper()
	return &recovery.TaskCheckpoint{Provider: "codex", NativeSessionID: "cadc08a9-0d73-4b44-af10-084a60b44f5b", TaskID: "unit-task", Status: "in-progress",
		SourceFile: filepath.Join(t.TempDir(), "synthetic-task.jsonl"), SourceBytes: 1, BoundaryOffset: 1, Sequence: 2, SourceDigest: strings.Repeat("0", 64)}
}

func controlFixture(t *testing.T, logging bool) (*Broker, *controlProcess, Session) {
	t.Helper()
	b, store, _ := fixture(t)
	if logging {
		enableLogging(t, store)
	}
	p := &controlProcess{fakeProcess: fake(), revision: 7, mode: "waiting", nativeEvidence: "process-state", configuration: boundTaskConfiguration(t), task: syntheticUnfinishedTask(t)}
	b.launch = func(request terminal.LaunchRequest, _ string) (process, error) {
		p.key = request.RecoveryKey
		return p, nil
	}
	s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	sendRecovery(t, b, s.ID, p.fakeProcess, recovery.Event{Kind: "provider", Mode: "waiting", Helper: "/bin/webmux", Platform: "linux"})
	eventually(t, func() bool { value, _ := b.Recovery("owner", s.ID); return value.Waiting && value.CanResumeCLI })
	return b, p, s
}

func TestRecoveryIgnoresLateOriginalPromptWhileReplacementWaits(t *testing.T) {
	b, _, s := controlFixture(t, true)
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[s.ID]
	r := e.run
	oldHelper := e.shellHelper
	packet, err := recovery.SignedPacket(recovery.Event{Kind: "shell", Instance: "original-shell", Helper: "/old/webmux", Platform: "linux", Cwd: "/old-project"}, e.value.RecoveryKey)
	if err != nil {
		t.Fatal(err)
	}
	var decoder recovery.Decoder
	_, events := decoder.Feed(packet)
	if len(events) != 1 {
		t.Fatal("missing authenticated shell event")
	}
	b.recoveryEventLocked(e, r, events[0])
	if e.shellReady || e.shellHelper != oldHelper || r.recoveryControl.Mode != "waiting" || r.recoveryControl.Instance != "waiting-worker" {
		t.Fatal("the old provider's prompt changed the replacement worker", e.shellReady, e.shellHelper, r.recoveryControl)
	}
}

func previewAction(t *testing.T, b *Broker, id, kind string) RecoveryRequest {
	t.Helper()
	view, err := b.Recovery("owner", id)
	if err != nil {
		t.Fatal(err)
	}
	actionID, err := uuid()
	if err != nil {
		t.Fatal(err)
	}
	return RecoveryRequest{ID: actionID, Kind: kind, Revision: view.State.Revision, HostRevision: view.HostRevision, Instance: view.Instance}
}

func TestRecoveryPollStartsAfterDamagedProviderFrame(t *testing.T) {
	b, _, _ := fixture(t)
	p := &controlProcess{fakeProcess: fake(), revision: 7, mode: "waiting"}
	b.launch = func(request terminal.LaunchRequest, _ string) (process, error) {
		p.key = request.RecoveryKey
		return p, nil
	}
	s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	provider, err := recovery.SignedPacket(recovery.Event{Kind: "provider", Mode: "waiting"}, p.key)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := recovery.SignedPacket(recovery.Event{Kind: "shell", Instance: "foreign"}, "foreign-key")
	if err != nil {
		t.Fatal(err)
	}
	split := len(recovery.Prefix) + 16
	p.output(t, provider[:split]+"\x1b[?2026h\x1b[10;1H"+provider[split:]+foreign+"after-invalid-frames")
	eventually(t, func() bool {
		text, _ := b.Scrollback("owner", s.ID)
		return strings.Contains(text, "after-invalid-frames")
	})
	b.mu.Lock()
	polling := b.entries[s.ID].run.recoveryPolling
	b.mu.Unlock()
	if polling {
		t.Fatal("malformed or foreign evidence started host recovery polling")
	}
	sendRecovery(t, b, s.ID, p.fakeProcess, recovery.Event{Kind: "control", Mode: "waiting", Instance: "terminal-hint"})
	eventually(t, func() bool {
		view, _ := b.Recovery("owner", s.ID)
		return view.Waiting && view.HostRevision == 7 && view.Instance == "waiting-worker"
	})
}

func TestRecoveryRequiresFreshHostControlAfterTerminalMetadata(t *testing.T) {
	t.Run("terminal frame and same-revision snapshot", func(t *testing.T) {
		b, p, s := controlFixture(t, false)
		frame := recovery.Event{Kind: "control", Mode: "waiting", Instance: "late-viewer-worker"}
		packet, err := recovery.SignedPacket(frame, p.key)
		if err != nil {
			t.Fatal(err)
		}
		split := len(recovery.Prefix) + 16
		p.output(t, packet[:split]+"\x1b[?2026h\x1b[10;1H"+packet[split:]+"after-corrupt-frame")
		eventually(t, func() bool {
			view, _ := b.Scrollback("owner", s.ID)
			return strings.Contains(view, "after-corrupt-frame")
		})
		view, _ := b.Recovery("owner", s.ID)
		if !view.Waiting || view.Instance != "waiting-worker" {
			t.Fatalf("interleaved bytes changed authenticated control: %+v", view)
		}

		p.output(t, packet)
		eventually(t, func() bool {
			view, _ := b.Recovery("owner", s.ID)
			return view.Instance == frame.Instance && !view.Waiting
		})
		b.mu.Lock()
		entry := b.entries[s.ID]
		run := entry.run
		b.mu.Unlock()
		b.syncRecovery(entry, run)
		view, _ = b.Recovery("owner", s.ID)
		if !view.Waiting || view.Instance != "waiting-worker" {
			t.Fatalf("same host revision confirmed a different terminal worker: %+v", view)
		}
	})

	t.Run("failed poll invalidates the cached preview", func(t *testing.T) {
		b, p, s := controlFixture(t, false)
		input := previewAction(t, b, s.ID, "shell")
		b.mu.Lock()
		entry := b.entries[s.ID]
		run := entry.run
		b.mu.Unlock()
		p.mu.Lock()
		p.failPause = true
		p.mu.Unlock()
		b.syncRecovery(entry, run)
		view, _ := b.Recovery("owner", s.ID)
		if view.Waiting || !strings.Contains(view.Message, "host unavailable") {
			t.Fatalf("failed host poll still advertised recovery: %+v", view)
		}
		if _, err := b.Recover("owner", s.ID, input); !errors.Is(err, ErrRecoveryConflict) {
			t.Fatalf("recovery used the stale host preview: %v", err)
		}
		p.mu.Lock()
		actions := p.actions
		p.failPause = false
		p.mu.Unlock()
		if actions != 0 {
			t.Fatal("recovery action reached the worker without a fresh host observation")
		}
		b.syncRecovery(entry, run)
		view, _ = b.Recovery("owner", s.ID)
		if !view.Waiting || view.HostRevision != input.HostRevision {
			t.Fatalf("fresh evidence did not restore the same host revision: %+v", view)
		}
	})
}

func TestRecoveryReconcilesAuthenticatedReadyShell(t *testing.T) {
	for _, tc := range []struct {
		name          string
		ready         bool
		foreign       bool
		priorNative   bool
		intentOutcome string
		wantPending   bool
	}{
		{name: "ready shell", ready: true},
		{name: "active without shell readiness", wantPending: true},
		{name: "foreign event", ready: true, foreign: true, wantPending: true},
		{name: "historical native conversation", ready: true, priorNative: true, wantPending: true},
		{name: "uncertain controller action", ready: true, intentOutcome: "uncertain", wantPending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _, _ := fixture(t)
			s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
			if err != nil {
				t.Fatal(err)
			}
			b.mu.Lock()
			e := b.entries[s.ID]
			prior := &recovery.State{Version: 1, Revision: 2, Pending: true, Disposition: "waiting",
				Activity: &recovery.Activity{Running: true, ShellInstance: "old-shell", Command: "make test"}}
			if tc.priorNative {
				prior.Activity.CLI = "codex"
			}
			if tc.intentOutcome != "" {
				prior.Intent = &recovery.Intent{Outcome: tc.intentOutcome}
			}
			e.value.Recovery = prior
			key := e.value.RecoveryKey
			if tc.foreign {
				key = "other-owner-key"
			}
			events, err := recovery.SignedHostEvents(recovery.HostState{
				Control: &recovery.Event{Kind: "control", Mode: "active", Instance: "new-shell", Ready: tc.ready},
			}, key)
			if err != nil {
				b.mu.Unlock()
				t.Fatal(err)
			}
			b.applyRecoverySnapshotLocked(e, e.run, recovery.RPCResponse{Revision: 8, Events: events})
			b.mu.Unlock()

			view, err := b.RecoverySummary("owner", s.ID)
			if err != nil || view.State == nil || view.State.Pending != tc.wantPending {
				t.Fatalf("unexpected recovery state: %+v, %v", view, err)
			}
			if tc.wantPending {
				if view.State.Disposition != "waiting" {
					t.Fatalf("changed pending disposition: %+v", view.State)
				}
				return
			}
			if !view.ShellReady || view.Waiting || view.State.Disposition != "reattached" || view.State.Intent != nil ||
				view.State.Activity == nil || view.State.Activity.Command != "make test" || view.State.Revision != 3 {
				t.Fatalf("did not reconcile ready shell and preserve history: %+v", view)
			}
			var saved struct{ Sessions []Session }
			if err := b.store.ReadSessions(&saved); err != nil {
				t.Fatal(err)
			}
			if len(saved.Sessions) != 1 || saved.Sessions[0].Recovery == nil || saved.Sessions[0].Recovery.Pending ||
				saved.Sessions[0].Recovery.Disposition != "reattached" {
				t.Fatalf("did not persist reconciled recovery status: %+v", saved)
			}
		})
	}
}

func TestMissingNativeIdentityOffersExplicitPickerWithoutClaimingRecovery(t *testing.T) {
	b, _, s := controlFixture(t, false)
	b.mu.Lock()
	state := b.entries[s.ID].value.Recovery
	state.Activity.NativeSessionID = ""
	state.Activity.NativeStateFile = ""
	state.Activity.NativeEvidence = "unavailable"
	b.mu.Unlock()
	view, err := b.Recovery("owner", s.ID)
	if err != nil || !view.CanChooseNative || view.CanResumeCLI || !strings.Contains(view.Message, "select your saved conversation") {
		t.Fatal(view, err)
	}
	b.mu.Lock()
	state.Activity.Configuration.ManualReason = "Restore this invocation manually."
	b.mu.Unlock()
	view, err = b.Recovery("owner", s.ID)
	if err != nil || view.CanChooseNative || view.CanResumeCLI {
		t.Fatal("manual-only configuration offered native recovery", view, err)
	}
}

func TestBrokerRecoveryBindsPreviewOwnerAndConsumesOnlyOnce(t *testing.T) {
	b, p, s := controlFixture(t, false)
	input := previewAction(t, b, s.ID, "native")
	if _, err := b.Recover("other", s.ID, input); !errors.Is(err, ErrNotFound) {
		t.Fatal("crossed owner boundary", err)
	}
	stale := input
	stale.HostRevision--
	if _, err := b.Recover("owner", s.ID, stale); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatal("accepted stale host preview", err)
	}
	stale = input
	stale.Revision--
	if _, err := b.Recover("owner", s.ID, stale); !errors.Is(err, ErrRecoveryPreviewStale) {
		t.Fatal("stale broker revision was not identified before dispatch", err)
	}
	if err := b.Input("owner", s.ID, "unapproved draft"); !errors.Is(err, ErrRecoveryWaiting) {
		t.Fatal("waiting provider accepted terminal input", err)
	}
	for i := 0; i < 2; i++ {
		result, err := b.Recover("owner", s.ID, input)
		if err != nil || result.Outcome != "consumed" {
			t.Fatal(result, err)
		}
	}
	p.mu.Lock()
	actions := p.actions
	p.mu.Unlock()
	if actions != 1 {
		t.Fatalf("duplicate execution requests: %d", actions)
	}
	altered := input
	altered.Context, altered.Confirm = "changed handoff", true
	if _, err := b.Recover("owner", s.ID, altered); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatal("reused action identity with different contents", err)
	}
	var saved document
	if err := b.store.ReadSessions(&saved); err != nil {
		t.Fatal(err)
	}
	if saved.Sessions[0].Recovery.Intent.Outcome != "consumed" {
		t.Fatal("consumption was not persisted")
	}
}

func TestBrokerRecoveryDoesNotReplayOrShareWithoutConsent(t *testing.T) {
	b, p, s := controlFixture(t, false)
	for _, kind := range []string{"replay", "native"} {
		input := previewAction(t, b, s.ID, kind)
		if kind == "native" {
			input.Context = "private selected output"
		}
		if _, err := b.Recover("owner", s.ID, input); err == nil {
			t.Fatal("unapproved replay/handoff reached the host")
		}
	}
	p.mu.Lock()
	actions := p.actions
	p.mu.Unlock()
	if actions != 0 {
		t.Fatal("unapproved request invoked execution host")
	}
}

func TestAutomaticRecoveryIsOptInAndDoesNotRetryAnUncertainAction(t *testing.T) {
	b, p, s := controlFixture(t, true)
	p.mu.Lock()
	p.actionError, p.actionOutcome = "response lost", "uncertain"
	p.mu.Unlock()
	input := previewAction(t, b, s.ID, "native")
	if _, err := b.Recover("owner", s.ID, input); err == nil {
		t.Fatal("uncertain action reported success")
	}
	if err := b.SetAutoRecovery("owner", s.ID, true); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	e := b.entries[s.ID]
	r := e.run
	b.mu.Unlock()
	b.syncRecovery(e, r)
	p.mu.Lock()
	actions := p.actions
	p.mu.Unlock()
	if actions != 1 {
		t.Fatal("automatic recovery retried uncertain execution")
	}
	view, _ := b.Recovery("owner", s.ID)
	if view.State.Disposition != "execution-uncertain" {
		t.Fatal("uncertainty was lost", view.State.Disposition)
	}
}

func TestBrokerReconcilesOnlyOriginalAuthenticatedReceiptAfterRestart(t *testing.T) {
	b, p, s := controlFixture(t, false)
	p.mu.Lock()
	p.actionError, p.actionOutcome = "response lost", "uncertain"
	p.mu.Unlock()
	input := previewAction(t, b, s.ID, "native")
	if _, err := b.Recover("owner", s.ID, input); err == nil {
		t.Fatal("lost reply was reported as consumed")
	}
	if err := b.MarkCleanShutdown(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	next, worker := reopen(t, b)
	if err := next.Restore(); err != nil {
		t.Fatal(err)
	}
	syncRestored(t, next, s.ID)

	intentOutcome := func(want string) {
		t.Helper()
		view, err := next.RecoverySummary("owner", s.ID)
		if err != nil || view.State.Intent == nil || view.State.Intent.ID != input.ID || view.State.Intent.Outcome != want {
			t.Fatalf("intent outcome = %+v, want %s, %v", view.State.Intent, want, err)
		}
	}
	intentOutcome("uncertain")
	wantReceipt := recovery.ActionReceiptQuery{ID: input.ID, Instance: input.Instance}
	worker.mu.Lock()
	queried := worker.receiptFor
	worker.mu.Unlock()
	if queried == nil || *queried != wantReceipt {
		t.Fatalf("poll did not specifically ask for the original worker receipt: %+v", queried)
	}
	receipt := recovery.Event{Kind: "control", Mode: recovery.ActionConsumedControl, SessionID: input.ID, Instance: input.Instance}
	signed := func(event recovery.Event) *recovery.Event {
		t.Helper()
		packet, err := recovery.SignedPacket(event, worker.key)
		if err != nil {
			t.Fatal(err)
		}
		var decoder recovery.Decoder
		_, events := decoder.Feed(packet)
		return &events[0]
	}
	wrongID := receipt
	wrongID.SessionID = "different-action"
	for _, scenario := range []struct {
		receipt  *recovery.Event
		mode     string
		instance string
	}{
		{nil, "consumed", input.Instance},
		{&receipt, "consumed", input.Instance},
		{signed(wrongID), "consumed", input.Instance},
		{signed(receipt), "waiting", input.Instance},
		{signed(receipt), "active", "replacement-worker"},
	} {
		worker.mu.Lock()
		worker.actionReceipt, worker.mode, worker.controlInstance = scenario.receipt, scenario.mode, scenario.instance
		worker.mu.Unlock()
		syncRestored(t, next, s.ID)
		intentOutcome("uncertain")
	}
	worker.mu.Lock()
	worker.actionReceipt, worker.mode, worker.controlInstance = signed(receipt), "consumed", input.Instance
	worker.mu.Unlock()
	restoreSave := blockSessionSave(t, next.store)
	syncRestored(t, next, s.ID)
	restoreSave()
	intentOutcome("uncertain")
	syncRestored(t, next, s.ID)
	intentOutcome("consumed")
	saved := readDocument(t, next)
	if intent := saved.Sessions[0].Recovery.Intent; intent == nil || intent.ID != input.ID || intent.Outcome != "consumed" {
		t.Fatalf("consumed receipt not persisted: %+v", intent)
	}
	worker.mu.Lock()
	actions := worker.actions
	worker.mu.Unlock()
	if actions != 0 {
		t.Fatalf("readback dispatched %d recovery actions", actions)
	}
}

func TestAutomaticRecoveryResumesOnceAfterOptIn(t *testing.T) {
	b, p, s := controlFixture(t, true)
	p.mu.Lock()
	actions := p.actions
	p.mu.Unlock()
	if actions != 0 {
		t.Fatal("native resume ran before opt-in")
	}
	if err := b.SetAutoRecovery("owner", s.ID, true); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	e := b.entries[s.ID]
	r := e.run
	b.mu.Unlock()
	b.syncRecovery(e, r)
	b.syncRecovery(e, r)
	p.mu.Lock()
	actions = p.actions
	p.mu.Unlock()
	if actions != 1 {
		t.Fatalf("automatic resume ran %d times", actions)
	}
}

func TestAutomaticRecoveryRequiresCurrentNativeIdentityEvidence(t *testing.T) {
	for _, evidence := range []string{"", "launch-selector", "unavailable"} {
		t.Run("evidence="+evidence, func(t *testing.T) {
			b, p, s := controlFixture(t, true)
			p.mu.Lock()
			p.nativeEvidence = evidence
			p.revision++
			p.mu.Unlock()
			if err := b.SetAutoRecovery("owner", s.ID, true); err != nil {
				t.Fatal(err)
			}
			b.mu.Lock()
			e, r := b.entries[s.ID], b.entries[s.ID].run
			b.mu.Unlock()
			b.syncRecovery(e, r)
			b.syncRecovery(e, r)
			p.mu.Lock()
			actions := p.actions
			p.mu.Unlock()
			if actions != 0 {
				t.Fatal("automatic resume used an unverified active conversation", actions)
			}
			view, err := b.Recovery("owner", s.ID)
			if err != nil || view.State.Activity.NativeEvidence != evidence || !view.CanResumeCLI {
				t.Fatal("lost uncertainty or the explicit exact-session choice", view, err)
			}
			// The owner can still deliberately select the exact displayed
			// conversation. Missing provenance only excludes automatic choice.
			if _, err := b.Recover("owner", s.ID, previewAction(t, b, s.ID, "native")); err != nil {
				t.Fatal("explicit native continuation was blocked", err)
			}
		})
	}
}

func TestUnrecordedInlinePolicyDoesNotOfferOrAutomaticallyRunNativeRecovery(t *testing.T) {
	b, p, s := controlFixture(t, true)
	p.mu.Lock()
	p.configuration = &recovery.NativeConfiguration{Roots: map[string]string{}, ManualReason: "Original inline settings require manual restoration."}
	p.revision++
	p.mu.Unlock()
	b.mu.Lock()
	e := b.entries[s.ID]
	r := e.run
	b.mu.Unlock()
	b.syncRecovery(e, r)
	if err := b.SetAutoRecovery("owner", s.ID, true); err != nil {
		t.Fatal(err)
	}
	b.syncRecovery(e, r)
	p.mu.Lock()
	actions := p.actions
	p.mu.Unlock()
	view, err := b.Recovery("owner", s.ID)
	if err != nil || actions != 0 || view.CanResumeCLI || !strings.Contains(view.Message, "Original inline settings") {
		t.Fatalf("native recovery discarded the original policy: actions=%d view=%+v error=%v", actions, view, err)
	}
}

func TestPauseRequiresHostAcknowledgementAndSurvivesRestart(t *testing.T) {
	b, p, s := controlFixture(t, true)
	p.mu.Lock()
	p.failPause = true
	p.mu.Unlock()
	if err := b.ToggleTranscript("owner", s.ID, ""); err == nil {
		t.Fatal("pause succeeded without host acknowledgement")
	}
	b.mu.Lock()
	active := b.entries[s.ID].run.log.active()
	b.mu.Unlock()
	if !active {
		t.Fatal("logging paused while host capture remained enabled")
	}
	p.mu.Lock()
	p.failPause = false
	p.mu.Unlock()
	if err := b.ToggleTranscript("owner", s.ID, ""); err != nil {
		t.Fatal(err)
	}
	next, err := newBroker(b.store, nil, func(terminal.LaunchRequest, string) (process, error) { return fake(), nil })
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err := next.Restore(); err != nil {
		t.Fatal(err)
	}
	next.mu.Lock()
	restored := next.entries[s.ID]
	active = restored.run.log.active()
	preference := restored.value.TranscriptEnabled
	next.mu.Unlock()
	if active || preference == nil || *preference {
		t.Fatal("paused capture was reenabled by the global default")
	}
}

func TestBrokerNativePickerRequiresOwnerConfirmationAndUsesVersionedAction(t *testing.T) {
	b, p, s := controlFixture(t, false)
	input := previewAction(t, b, s.ID, "native-picker")
	if _, err := b.Recover("other", s.ID, input); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := b.Recover("owner", s.ID, input); err == nil {
		t.Fatal("picker did not require confirmation")
	}
	input.Confirm = true
	result, err := b.Recover("owner", s.ID, input)
	if err != nil || result.Outcome != "consumed" {
		t.Fatal(result, err)
	}
	p.mu.Lock()
	kind, actions := p.lastKind, p.actions
	p.mu.Unlock()
	if kind != recovery.NativePickerAction || actions != 1 {
		t.Fatal("picker was an unversioned or duplicate native action", kind, actions)
	}
	if _, err := b.Recover("owner", s.ID, input); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.actions != 1 {
		t.Fatal("picker retried with a second execution")
	}
}

func TestBrokerNativeSelectionRequiresValidExplicitIntent(t *testing.T) {
	b, _, s := controlFixture(t, false)
	input := previewAction(t, b, s.ID, "native")
	input.NativeSessionID = "cadc08a9-0d73-4b44-af10-084a60b44f5b"
	if _, err := b.Recover("owner", s.ID, input); err == nil {
		t.Fatal("selected conversation without owner confirmation")
	}
	input.Confirm = true
	input.NativeSessionID = "not-an-id"
	if _, err := b.Recover("owner", s.ID, input); err == nil {
		t.Fatal("accepted an invalid explicit native ID")
	}
}

func TestBrokerReportsNativeExitAfterConsumingRecover(t *testing.T) {
	b, p, session := controlFixture(t, false)
	input := previewAction(t, b, session.ID, "native")
	if result, err := b.Recover("owner", session.ID, input); err != nil || result.Outcome != "consumed" {
		t.Fatal(result, err)
	}
	b.mu.Lock()
	entry := b.entries[session.ID]
	r := entry.run
	b.mu.Unlock()
	p.mu.Lock()
	p.mode = "active"
	p.nativeFailureID = "f57365be-4730-43ab-98e2-e3dfa58060b5"
	p.revision++
	p.mu.Unlock()
	b.syncRecovery(entry, r)
	view, err := b.RecoverySummary("owner", session.ID)
	if err != nil || view.State.Disposition != "resumed" {
		t.Fatal("an unrelated failure changed recovery", view, err)
	}
	viewer, err := b.Join("owner", session.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Leave("owner", session.ID, viewer.ID)
	p.mu.Lock()
	p.nativeFailureID = input.ID
	p.revision++
	p.mu.Unlock()
	b.syncRecovery(entry, r)
	view, err = b.RecoverySummary("owner", session.ID)
	if err != nil || view.Waiting || view.State.Disposition != recovery.NativeRecoveryFailedControl ||
		view.State.Activity.Running || !strings.Contains(view.Message, "exited with an error") {
		t.Fatal("native failure was not reported", view, err)
	}
	eventually(t, func() bool {
		select {
		case <-viewer.Ready():
			event := viewer.Take()
			return event["type"] == "recovery_status" && event["message"] == nativeRecoveryFailedMessage
		default:
			return false
		}
	})
	if result, err := b.Recover("owner", session.ID, input); err != nil || result.Outcome != "consumed" {
		t.Fatal("failed launch lost the consumed receipt", result, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.actions != 1 {
		t.Fatalf("failure redispatched the native action: %d requests", p.actions)
	}
}
