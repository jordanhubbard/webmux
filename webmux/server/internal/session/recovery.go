package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

const nativeRecoveryFailedMessage = "The recovered application exited with an error. Check the terminal for details."

// RecoveryView is owner-scoped like the terminal itself. History is plain text;
// browser/clipboard/shell protocol packets are never replayed from disk.
type RecoveryView struct {
	CanChooseNative  bool            `json:"can_choose_native"`
	CanRestart       bool            `json:"can_restart"`
	RestartSelection string          `json:"restart_selection,omitempty"`
	ProjectLabel     string          `json:"project_label,omitempty"`
	Live             bool            `json:"live"`
	Waiting          bool            `json:"waiting"`
	HostRevision     uint64          `json:"host_revision"`
	Instance         string          `json:"instance"`
	Warning          string          `json:"warning,omitempty"`
	CanResumeCLI     bool            `json:"can_resume_cli"`
	CanReplay        bool            `json:"can_replay"`
	SessionID        string          `json:"session_id"`
	Hostname         string          `json:"hostname"`
	Transport        string          `json:"transport"`
	LifecycleOwner   string          `json:"lifecycle_owner"`
	State            *recovery.State `json:"state,omitempty"`
	History          string          `json:"history"`
	ManagedReview    bool            `json:"managed_review,omitempty"`
	HistoryAvailable bool            `json:"history_available"`
	ShellReady       bool            `json:"shell_ready"`
	Message          string          `json:"message"`
}

func (b *Broker) Recovery(owner, id string) (RecoveryView, error) {
	return b.recoveryView(owner, id, true)
}

// RecoverySummary supplies action guards without loading excerpts or making a
// remote restart-preview call for an already live terminal.
func (b *Broker) RecoverySummary(owner, id string) (RecoveryView, error) {
	return b.recoveryView(owner, id, false)
}

func (b *Broker) recoveryView(owner, id string, includeHistory bool) (RecoveryView, error) {
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return RecoveryView{}, err
	}
	s := e.value.clone()
	ready := e.shellReady
	helper, platform := e.shellHelper, e.shellPlatform
	var control *recovery.Event
	var hostRevision uint64
	var controlError string
	var hostReady bool
	var warning string
	live := e.run != nil
	recording := live && e.run.log.active()
	restarting := live && e.run.restarting.Load()
	var restartController recoveryController
	if live && ordinaryLocal(e.value) && !e.value.LocalOwnerManaged && e.value.LocalStop == nil {
		restartController, _ = e.run.process.(recoveryController)
	}
	if e.run != nil {
		control = e.run.recoveryControl
		hostReady = e.run.recoveryReady
		warning = e.run.recoveryWarning
		hostRevision, controlError = e.run.recoveryRevision, e.run.recoveryError
		ready = ready && controlError == ""
	}
	b.mu.Unlock()
	view := RecoveryView{SessionID: id, Hostname: s.Hostname, Transport: s.Transport, LifecycleOwner: "webmux", State: s.Recovery, ShellReady: ready, Message: "No recorded activity is available. Reconnect or recover this session manually."}
	view.Live, view.ProjectLabel = live, s.ProjectLabel
	if s.ManagedThread != "" {
		view.LifecycleOwner = "managed-native"
		view.Message = "This pane views an independently supervised coding job. Reconnect checks its current worker; closing the pane does not stop or restart the job."
	}

	if includeHistory && restartController != nil && !restarting && !recoveryIntentUnresolved(s.Recovery) &&
		(control == nil || control.Mode == "active" || control.Mode == "waiting") {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		preview := restartController.RecoveryRPC(ctx, recovery.RPCRequest{Operation: "restart-preview"})
		cancel()
		if preview.Error == "" && len(preview.RestartSelection) == 64 {
			view.CanRestart, view.RestartSelection = true, preview.RestartSelection
			if view.State == nil {
				view.State = &recovery.State{Version: 1}
			}
		}
	}
	view.HostRevision = hostRevision
	view.Warning = warning
	if control != nil {
		view.Waiting, view.Instance = control.Mode == "waiting" && hostReady, control.Instance
	}
	if s.ManagedThread == "" && s.HasSavedFields() {
		view.LifecycleOwner = "saved-attachment"
	}
	if s.Agent() {
		view.LifecycleOwner = "agent"
	}
	if live && view.LifecycleOwner == "webmux" && !recording {
		view.Warning = strings.TrimSpace(view.Warning + " Automatic task recovery is unavailable while session recording is off. Enable session logging in Settings, or resume recording for this window, to capture future work.")
	}
	if s.Recovery != nil && s.Recovery.Activity != nil && view.Waiting && view.LifecycleOwner == "webmux" {
		a := s.Recovery.Activity
		view.CanResumeCLI = helper != "" && a.NativeRecoverable()
		view.CanChooseNative = helper != "" && a.CLI == "codex" && !view.CanResumeCLI && (a.Configuration == nil || a.Configuration.ManualReason == "")
		view.CanReplay = !s.Recovery.ManualRebind && a.Replayable && (platform == "linux" || platform == "darwin")
	}
	if s.Recovery == nil {
		if controlError != "" {
			view.Message = controlError
		}
		if s.HasSavedFields() {
			view.Message = externalSessionMessage(s)
		}
		return view, nil
	}
	var histories []string
	for _, name := range s.Recovery.Transcripts {
		if !includeHistory {
			break
		}
		text, err := recovery.History(filepath.Join(b.store.Home, "logs", "sessions"), name)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				b.logger.Warn("read recovery history", "session_id", id, "error", err)
			}
			continue
		}
		if text != "" {
			histories = append(histories, text)
		}
	}
	view.History = strings.Join(histories, "\r\n")
	if len(view.History) > recovery.MaxHistoryBytes {
		view.History = strings.ToValidUTF8(view.History[len(view.History)-recovery.MaxHistoryBytes:], "")
	}
	view.HistoryAvailable = view.History != ""
	if s.ManagedThread != "" {
		return view, nil
	}
	if s.Recovery.Activity != nil {
		view.Message = "Review the recorded activity and available history before continuing."
	} else if view.HistoryAvailable {
		view.Message = "Previous terminal output is available; no reliable command was recorded."
	}
	if s.Recovery.Disposition == "reattached" {
		view.Message = "Reattached to the terminal provider. Reattachment alone does not establish that an interrupted task resumed."
		if !live {
			// The disposition records the last restore; the viewer can end later.
			view.Message = "This session was reattached, but its terminal has since ended. Retained terminal history remains available; reconnect to check whether the original process is still running."
		}
	}
	if s.Recovery.Disposition == "managed-unavailable" {
		view.Message = "The original managed session could not be reattached. Retained terminal history remains available. " + s.Recovery.ManagerMessage
	}
	if view.Waiting {
		switch {
		case view.CanChooseNative:
			view.Message = "Click Recover, then select your saved conversation in Codex."
		case !view.CanResumeCLI && s.Recovery.Activity != nil && s.Recovery.Activity.CLI != "":
			view.Message = "WebMux could not reopen the saved conversation. The terminal is still waiting."
		default:
			view.Message = "Click Recover to reopen this terminal."
		}
	}
	if s.Recovery.Intent != nil && s.Recovery.Intent.Kind == "native-picker" && s.Recovery.Intent.Outcome == "consumed" && !view.Waiting {
		view.Message = "Native conversation recovery was opened. Select or verify the saved conversation in the terminal; WebMux has not verified which conversation is selected."
	}
	if s.Recovery.Disposition == "execution-uncertain" {
		view.Message = "The previous recovery request may have started before the connection was lost. Refresh the host state before choosing another action."
	}
	if s.Recovery.Disposition == "manual-review" {
		view.Message = "WebMux stopped automatic OpenCode recovery before dispatch. Review the recorded work and choose how to continue."
	}
	if live && !view.Waiting && view.LifecycleOwner == "webmux" {
		view.Message += " This is a history preview. A connected terminal does not prove the application is responding. Restarting ends the current terminal work; it does not resume a conversation."
	}
	if restarting {
		view.Message = "Waiting for the replacement terminal to become ready. Select Refresh to check again before choosing how to continue."
	}
	if s.Recovery.Disposition == recovery.NativeRecoveryFailedControl {
		view.Message = nativeRecoveryFailedMessage
	}
	if controlError != "" {
		view.Message += " " + controlError
	}
	if a := s.Recovery.Activity; a != nil && a.Configuration != nil && a.Configuration.ManualReason != "" {
		view.Message += " " + a.Configuration.ManualReason
	}
	if s.HasSavedFields() {
		view.Message = externalSessionMessage(s)
	}
	return view, nil
}

func externalSessionMessage(s Session) string {
	if ExternalTmuxAttach(s.ExecArgv) {
		if s.ExternalTmux == nil {
			return "Review the current tmux destination before attaching this saved external window. Its original server cannot be verified from a socket/session name. Nothing was stopped."
		}
		return "This viewer uses an owner-reviewed tmux destination. Reconnect refuses a changed server/session and does not stop the external provider."
	}
	return "This saved attachment is not supported. Its current process and protocol have not been verified. Review its destination before attaching manually. Nothing was launched or stopped."
}

func (b *Broker) recoveryEventLocked(e *entry, r *run, event recovery.Event) {
	if !recovery.Verify(event, e.value.RecoveryKey) {
		return
	}
	// A dying provider can deliver its last prompt after a replacement worker
	// has published waiting control. Only that worker can make its shell ready.
	if control := r.recoveryControl; event.Kind == "shell" && control != nil && control.Mode == "waiting" && event.Instance != control.Instance {
		return
	}
	if event.Kind == "shell-exit" {
		if event.SessionID == e.value.ID && !e.value.Agent() && !e.value.HasSavedFields() {
			switch event.Mode {
			case "":
				r.shellExitEvidence = true
			case "direct-ssh":
				r.shellExitEvidence = e.value.Transport == "ssh" || e.value.Transport == ""
			}
		}
		return
	}
	if event.Kind == "coordination" {
		if e.value.CoordinationRemote() {
			if event.Coordination == "ssh-stream-local-configured" {
				e.value.CoordinationChannel = event.Coordination
			}
			if coordinationObservedDirectory(event) {
				observation := CoordinationObservation{Directory: event.Cwd}
				if e.value.CoordinationActivity != nil {
					observation = *e.value.CoordinationActivity
					observation.Directory = event.Cwd
				}
				e.value.CoordinationActivity = &observation
			}
		}
		return
	}
	// The terminal stream can lose the initial provider frame. Any later
	// authenticated recovery event can start polling for authoritative state.
	b.startRecoveryPollingLocked(e, r)
	// Keep only live directory/interface routing independently of recording.
	// Command text, argv and conversation identifiers remain behind the log gate.
	if (event.Kind == "shell" || event.Kind == "command" || event.Kind == "cli") && coordinationObservedDirectory(event) {
		observation := &CoordinationObservation{Directory: event.Cwd}
		if event.Kind == "cli" {
			observation.CLI, observation.Version, observation.Interface = event.CLI, event.Version, event.Coordination
		}
		e.value.CoordinationActivity = observation
	}
	if event.Kind == "shell" {
		if r.recoveryControl != nil && r.recoveryControl.Instance == event.Instance {
			copy := *r.recoveryControl
			copy.Mode = "active"
			copy.Ready = true
			b.setRecoveryControlLocked(e, r, &copy)
		}
		e.shellInstance, e.shellReady = event.Instance, true
		if r.awaitInitialShell {
			r.awaitInitialShell = false
			if r.inputDisplaySeen {
				r.releaseStartupInput()
			}
		}
		e.shellHelper, e.shellPlatform = event.Helper, event.Platform
		b.restoreRecoveryHistoryLocked(e, r)
		return
	}
	state := e.value.Recovery
	if event.Kind == "provider" {
		if !r.inputDisplaySeen {
			r.awaitInitialShell = r.inputReady != nil && event.Mode == "starting-shell"
		}
		e.shellHelper, e.shellPlatform = event.Helper, event.Platform
		if event.Platform == "windows" {
			// A prior consumed action can leave Pending false. The new
			// provider's waiting state is authoritative before its image.
			if event.Mode == "waiting" {
				if e.value.Recovery == nil {
					e.value.Recovery = &recovery.State{Version: 1}
				}
				e.value.Recovery.Pending = true
				state = e.value.Recovery
			}
			// The native viewer's fresh provider event precedes its screen
			// snapshot. Put old history in scrollback before that image, not
			// later when the asynchronous control-state poll completes.
			b.markConnectedLocked(e.value.ID, e, r)
			if !event.Survived || event.Mode == "waiting" {
				b.restoreRecoveryHistoryLocked(e, r)
			}
		}
		if state != nil && state.Pending && !hasOpenCodeRecoveryIntent(state) && event.Survived && event.Mode != "waiting" {
			state.Pending, state.Disposition = false, "reattached"
			state.Revision++
			if err := b.persistLocked(); err != nil {
				b.logger.Warn("save recovery reattachment", "error", err)
			}
		}
		return
	}
	if event.Kind == "control" {
		if r.recoveryControl == nil || r.recoveryControl.Mode != event.Mode || r.recoveryControl.Instance != event.Instance {
			r.recoveryReady = false
		}
		copy := event
		b.setRecoveryControlLocked(e, r, &copy)
		if event.Mode == "waiting" {
			e.shellReady = false
			b.restoreRecoveryHistoryLocked(e, r)
		}
		return
	}
	switch event.Kind {
	case "command", "cli":
		e.shellReady = false
	case "complete":
		// Unix prompt hooks report command completion before the shell is
		// ready for input. Windows cmd emits a shell event at launch only.
		if e.shellPlatform == "windows" {
			e.shellReady = true
		}
	}
	// Honor both global defaults and the per-session pause switch. Applications
	// cannot enable recording simply by printing a metadata packet.
	if !r.log.active() {
		return
	}
	if state == nil {
		state = &recovery.State{Version: 1}
		e.value.Recovery = state
	}
	previous := state.Clone()
	switch event.Kind {
	case "command":
		if event.Command == "" {
			return
		}
		e.shellReady = false
		command, replayable := recovery.SafeCommand(event.Command)
		replayable = replayable && !event.Redacted
		state.Activity = &recovery.Activity{Platform: event.Platform, Replayable: replayable, ShellInstance: event.Instance, Command: command, Cwd: event.Cwd, Source: "shell-integration", ObservedAt: now(), Running: true}
	case "cli":
		e.shellReady = false
		a := state.Activity
		if a == nil {
			a = &recovery.Activity{}
			state.Activity = a
		}
		a.CLI, a.CLIVersion, a.NativeSessionID, a.NativeStateFile = event.CLI, event.Version, event.SessionID, event.StateFile
		a.NativeEvidence = event.NativeEvidence
		a.Coordination = event.Coordination
		a.Configuration = event.Configuration.Clone()
		a.ShellInstance = event.Instance
		a.Platform = event.Platform
		a.Cwd, a.Argv, a.Source, a.Running = event.Cwd, append([]string(nil), event.Argv...), "cli-native-state", true
		if a.Command == "" {
			a.Command = strings.Join(event.Argv, " ")
		}
	case "complete":
		if state.Activity != nil && state.Activity.ShellInstance != event.Instance {
			return
		}
		if state.Activity != nil {
			state.Activity.Running = false
		}
	default:
		return
	}
	// Terminal hints describe current activity. Only the signed host outcome
	// can settle an OpenCode continuation action.
	if (event.Kind == "command" || event.Kind == "cli") && !hasOpenCodeRecoveryIntent(state) {
		state.Pending, state.Disposition = false, "active"
	}
	if reflect.DeepEqual(previous, state) {
		return
	}
	state.Revision++
	if state.Activity != nil {
		state.Activity.ObservedAt = now()
	}
	if err := b.persistLocked(); err != nil {
		b.logger.Warn("save recovery activity", "session_id", e.value.ID, "error", err)
	}
	b.broadcastLocked(e, Event{"type": "recovery_status", "session_id": e.value.ID, "recovery": state.Clone()})
}

// Recognition follows the observed execution host, not the controller OS. The
// selected host's InspectRepository subsequently validates/resolves the path.
func coordinationObservedDirectory(event recovery.Event) bool {
	switch event.Platform {
	case "linux", "darwin", "freebsd":
		return strings.HasPrefix(event.Cwd, "/")
	case "windows":
		value := strings.ReplaceAll(event.Cwd, "\\", "/")
		if len(value) >= 3 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) && value[1:3] == ":/" {
			return true
		}
		if strings.HasPrefix(value, "//") {
			parts := strings.Split(strings.TrimPrefix(value, "//"), "/")
			return len(parts) >= 2 && parts[0] != "" && parts[1] != "" && parts[0] != "." && parts[0] != ".." && parts[1] != "." && parts[1] != ".."
		}
		return false
	case "":
		return filepath.IsAbs(event.Cwd) // Legacy native observations.
	default:
		return false
	}
}

func (b *Broker) restoreRecoveryHistoryLocked(e *entry, r *run) {
	if e.historyRestored || e.value.Recovery == nil || !e.value.Recovery.Pending {
		return
	}
	e.historyRestored = true
	for i := len(e.value.Recovery.Transcripts) - 1; i >= 0; i-- {
		name := e.value.Recovery.Transcripts[i]
		if r.log != nil && r.log.name == name {
			continue
		}
		text, err := recovery.History(filepath.Join(b.store.Home, "logs", "sessions"), name)
		if err != nil || text == "" {
			continue
		}
		text = strings.ReplaceAll(text, "\n", "\r\n")
		text = "\r\n[Previous recorded output — review Recover work to continue]\r\n" + text + "\r\n[Current terminal]\r\n"
		if e.shellPlatform == "windows" {
			// Native console coordinates start at the viewport's top. Move
			// the complete plain history above it; the next native snapshot
			// paints the viewport and restores modes/cursor before live bytes.
			text = "\x1b[?1049l\x1b[?6l\x1b[r\x1b[0m\x1b[?7h" + text + strings.Repeat("\r\n", min(max(e.value.Rows, 1), 200)) + "\x1b[H"
		}
		e.appendReplay(text)
		b.broadcastLocked(e, Event{"type": "output", "session_id": e.value.ID, "data": text})
		break
	}
}
