package recovery

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
)

// HostState is scoped to an execution-host account and a stable WebMux session.
// Control survives logging pause; activity capture is gated by Recording.
type HostState struct {
	LinuxWorkload           *linuxWorkloadIdentity    `json:"linux_workload,omitempty"`
	LinuxStop               *linuxStopIntent          `json:"linux_stop,omitempty"`
	CodexWriter             *codexWriterWitness       `json:"codex_writer,omitempty"`
	WorkSources             map[string]WorkSourceInfo `json:"work_sources,omitempty"`
	BrowserControl          bool                      `json:"browser_control,omitempty"`
	BrowserRequest          *BrowserRequest           `json:"browser_request,omitempty"`
	KeyDigest               string                    `json:"key_digest"`
	Recording               bool                      `json:"recording"`
	ClaudeTurn              *claudeTurnReceipt        `json:"claude_turn,omitempty"`
	Revision                uint64                    `json:"revision"`
	Command                 *Event                    `json:"command,omitempty"`
	CLI                     *Event                    `json:"cli,omitempty"`
	Task                    *TaskCheckpoint           `json:"task,omitempty"`
	TaskCheckpoint          *TaskCheckpoint           `json:"task_checkpoint,omitempty"`
	TaskHistory             *TaskCheckpoint           `json:"task_history,omitempty"`
	WindowsRebootCheckpoint *windowsRebootCheckpoint  `json:"windows_reboot_checkpoint,omitempty"`
	TaskBarrier             bool                      `json:"task_barrier_required,omitempty"`
	Complete                *Event                    `json:"complete,omitempty"`
	Shell                   *Event                    `json:"shell,omitempty"`
	Provider                *Event                    `json:"provider,omitempty"`
	Control                 *Event                    `json:"control,omitempty"`
	NativeRecoveryFailure   string                    `json:"native_recovery_failure,omitempty"`
	Consumed                []string                  `json:"consumed,omitempty"`
	OpenCodeContinuation    *Event                    `json:"opencode_continuation,omitempty"`
	Replay                  *ReplayIntent             `json:"replay,omitempty"`
}

type ReplayIntent struct {
	Instance string `json:"instance"`
	Cwd      string `json:"cwd"`
	Command  string `json:"command"`
}

func keyDigest(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:])
}

func HostCacheRoot() (string, error) {
	if pinned := os.Getenv("WEBMUX_RECOVERY_CACHE_HOME"); pinned != "" {
		if !filepath.IsAbs(pinned) || strings.ContainsAny(pinned, "\x00\r\n") {
			return "", errors.New("invalid recovery cache root")
		}
		return pinned, nil
	}
	return os.UserCacheDir()
}

func hostStateDirectory(id string) (path string, cache string, err error) {
	if !nativeUUID.MatchString(id) {
		return "", "", errors.New("invalid recovery session identity")
	}
	cache, err = HostCacheRoot()
	if err != nil {
		return "", "", err
	}
	base := filepath.Join(cache, "webmux", "recovery")
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", "", err
	}
	path = filepath.Join(base, id)
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", "", err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", "", errors.New("recovery state directory is not an owned directory")
	}
	if err := os.Chmod(path, 0700); err != nil {
		return "", "", err
	}
	return path, cache, nil
}

func updateHostState(id, key string, create bool, change func(*HostState) error) (HostState, error) {
	return updateHostStateWithDurability(id, key, create, false, change)
}

func updateHostStateWithDurability(id, key string, create, automatic bool, change func(*HostState) error) (HostState, error) {
	return withAuthenticatedHostState(id, key, create, func(root *os.Root, cache string, state *HostState, missing bool) (func() error, error) {
		return publishHostState(root, cache, id, state, missing, automatic, change, false)
	})
}

func authenticateCoordinationObservation(id, key string) error {
	_, err := withAuthenticatedHostState(id, key, false, nil)
	return err
}

type hostStateUpdate func(*os.Root, string, *HostState, bool) (func() error, error)

func withAuthenticatedHostState(id, key string, create bool, use hostStateUpdate) (HostState, error) {
	if len(key) != 32 {
		return HostState{}, errors.New("missing recovery authentication key")
	}
	if _, err := hex.DecodeString(key); err != nil {
		return HostState{}, errors.New("invalid recovery authentication key")
	}
	dir, cache, err := hostStateDirectory(id)
	if err != nil {
		return HostState{}, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return HostState{}, err
	}
	defer root.Close()
	var state HostState
	complete, err := withHostStateLock(root, cache, key, create, &state, use)
	if err != nil {
		return HostState{}, err
	}
	// The Windows parent namespace can be persisted after releasing the state
	// lock. No checkpoint or consumed action is acknowledged until it succeeds,
	// and the directory root stays pinned until verification completes.
	if complete != nil {
		if err := complete(); err != nil {
			return HostState{}, err
		}
	}
	return state, nil
}

func withHostStateLock(root *os.Root, cache, key string, create bool, state *HostState, use hostStateUpdate) (func() error, error) {
	if info, err := root.Lstat("state.lock"); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("recovery lock is not a regular file")
	}
	lock, err := root.OpenFile("state.lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if err := lockStateFile(lock); err != nil {
		return nil, err
	}
	defer unlockStateFile(lock)
	if info, err := root.Lstat("state.json"); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("recovery state is not a regular file")
	}
	file, err := root.Open("state.json")
	if err == nil {
		info, statErr := file.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > 192<<10 {
			_ = file.Close()
			return nil, errors.New("invalid execution-host recovery state")
		}
		err = json.NewDecoder(io.LimitReader(file, 192<<10)).Decode(state)
		_ = file.Close()
		if err != nil {
			return nil, err
		}
	} else if errors.Is(err, os.ErrNotExist) && create {
		state.KeyDigest = keyDigest(key)
	} else {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(state.KeyDigest), []byte(keyDigest(key))) != 1 {
		return nil, errors.New("recovery session authentication failed")
	}
	if use != nil {
		return use(root, cache, state, file == nil)
	}
	return nil, nil
}

func publishHostState(root *os.Root, cache, id string, state *HostState, missing, automatic bool, change func(*HostState) error, deferUnchangedBarrier bool) (func() error, error) {
	if automatic {
		if err := requireAutomaticHostPublication(root); err != nil {
			return nil, err
		}
	}
	before, _ := json.Marshal(state)
	taskPublication := hasTaskPublicationEvidence(state)
	if change != nil {
		if err := change(state); err != nil {
			return nil, err
		}
	}
	if !state.Recording {
		state.ClaudeTurn = nil
		state.CodexWriter = nil
	}
	after, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(before, after) || missing {
		// On Windows retain the need for the namespace barrier even when
		// a provider switch removes the last native checkpoint.
		taskPublication = taskPublication || hasTaskPublicationEvidence(state)
		if runtime.GOOS == "windows" && taskPublication {
			state.TaskBarrier = true
		}
		state.Revision++
		after, err = json.Marshal(state)
		if err != nil {
			return nil, err
		}
		if len(after) > 192<<10 {
			return nil, errors.New("execution-host recovery state exceeds its limit")
		}
		name, err := NewInstance()
		if err != nil {
			return nil, err
		}
		name = "state-" + name + ".tmp"
		temporary, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		defer root.Remove(name)
		_, writeErr := temporary.Write(after)
		syncErr := temporary.Sync()
		closeErr := temporary.Close()
		if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
			return nil, err
		}
		if err := root.Rename(name, "state.json"); err != nil {
			return nil, err
		}
	} else if deferUnchangedBarrier {
		return nil, nil
	}
	// Publication and its namespace must be stable before a checkpoint or a
	// consumed intent can be acknowledged. Also repair a previous failed
	// publication barrier before exposing an unchanged, already-visible state.
	return syncHostPublication(root, cache, id, automatic || taskPublication)
}

func hasTaskPublicationEvidence(state *HostState) bool {
	return state.TaskBarrier || state.TaskCheckpoint != nil || state.TaskHistory != nil ||
		len(state.Consumed) > 0 || taskHistoryAnchor(state.Task)
}

func InitializeHostState(id, key string, recording bool) error {
	_, err := updateHostState(id, key, true, func(state *HostState) error { state.Recording = recording; return nil })
	return err
}

// A host cache can be lost independently of the controller's durable session
// file. Seed only an empty cache; newer execution-host observations always win.
func InitializeHostEvidence(id, key string, recording bool, seed *Activity) error {
	if _, err := updateHostState(id, key, true, func(state *HostState) error {
		if state.Revision == 0 {
			state.Recording = recording
		}
		return nil
	}); err != nil {
		return err
	}
	if seed == nil {
		return nil
	}
	_, err := updateHostState(id, key, false, func(state *HostState) error {
		if state.Command != nil || state.CLI != nil {
			return nil
		}
		command, replayable := SafeCommand(seed.Command)
		event := Event{Kind: "command", Instance: seed.ShellInstance, Platform: seed.Platform, Cwd: seed.Cwd, Command: command, Redacted: !seed.Replayable || !replayable}
		if _, err := SignedPacket(event, key); err != nil {
			return err
		}
		state.Command = &event
		if seed.CLI != "" {
			native := Event{Coordination: seed.Coordination, Kind: "cli", Instance: seed.ShellInstance, Platform: seed.Platform, Cwd: seed.Cwd, CLI: seed.CLI, Version: seed.CLIVersion, SessionID: seed.NativeSessionID, StateFile: seed.NativeStateFile, Argv: safeArgv(seed.Argv)}
			native.NativeEvidence = seed.NativeEvidence
			if native.NativeEvidence == rebootCheckpointEvidence {
				native.NativeEvidence = "unavailable"
			}
			native.Configuration = seed.Configuration.Clone()
			if _, err := SignedPacket(native, key); err != nil {
				return err
			}
			state.CLI = &native
		}
		if !seed.Running {
			state.Complete = &Event{Kind: "complete", Instance: seed.ShellInstance}
		}
		return nil
	})
	return err
}

func RecordHostEvent(event Event) error {
	id, key := os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY")
	if id == "" || key == "" {
		return nil
	}
	if event.NativeEvidence == rebootCheckpointEvidence || event.NativeEvidence == codexWriterExitEvidence {
		return errors.New("process exit evidence is derived from host state")
	}
	if err := event.Validate(); err != nil {
		return err
	}
	if _, err := SignedPacket(event, key); err != nil {
		return err
	}
	_, err := updateHostState(id, key, false, func(state *HostState) error {
		// The old login shell can finish after its tmux provider is replaced.
		// Its final prompt must not turn the new waiting worker into an active
		// provider or overwrite the activity that worker is about to recover.
		if control := state.Control; event.Kind == "shell" && control != nil && control.Mode == "waiting" && event.Instance != control.Instance {
			return nil
		}
		event.Signature = ""
		writer := event.codexWriter
		event.codexWriter = nil
		if event.Instance != "" && (event.Kind == "shell" || event.Kind == "command" || event.Kind == "cli") && (state.Control == nil || event.Instance == state.Control.Instance || event.Kind == "shell") {
			state.Control = &Event{Kind: "control", Mode: "active", Instance: event.Instance, Helper: event.Helper, Platform: event.Platform, Ready: event.Kind == "shell"}
		}
		switch event.Kind {
		case "provider":
			state.Provider = &event
		case "control":
			state.Control = &event
		case "shell":
			// No new command/directory content is retained while capture is paused.
			if event.Instance != "" && cachedActivity(*state).ShellInstance == event.Instance {
				state.Complete = &Event{Kind: "complete", Instance: event.Instance}
			}
			if state.Recording {
				state.Shell = &event
			}
		case "command":
			if state.Recording {
				var replayable bool
				event.Command, replayable = SafeCommand(event.Command)
				event.Redacted = event.Redacted || !replayable
				state.Command, state.CLI, state.Complete = &event, nil, nil
				state.ClaudeTurn = nil
				state.CodexWriter = nil
				state.Task = nil
			}
		case "cli":
			if state.Recording {
				event.Argv = safeArgv(event.Argv)
				state.recordCodexWriter(event, writer, key)
				if turn := state.ClaudeTurn; turn != nil && (event.CLI != "claude" || event.Instance != turn.Instance ||
					ValidNativeID("claude", event.SessionID) && event.SessionID != turn.SessionID) {
					state.ClaudeTurn = nil
				}
				for _, checkpoint := range []*TaskCheckpoint{state.TaskCheckpoint, state.TaskHistory} {
					if checkpoint != nil && ValidNativeID(event.CLI, event.SessionID) &&
						(checkpoint.Provider != event.CLI || checkpoint.NativeSessionID != event.SessionID) {
						state.TaskCheckpoint, state.TaskHistory = nil, nil
						break
					}
				}
				if !reflect.DeepEqual(state.CLI, &event) {
					state.Task = nil
				}
				state.CLI = &event
				state.Complete = nil
			}
		case "complete":
			if state.Recording {
				state.Complete = &event
			}
		}
		return nil
	})
	return err
}

func SignedHostEvents(state HostState, key string) ([]Event, error) {
	var result []Event
	events := []*Event{state.Provider, state.Command, state.CLI, state.Complete, state.Shell}
	// Keep the actual control event last for controllers that do not
	// distinguish execution receipts from the current control state.
	if state.Control != nil && nativeUUID.MatchString(state.NativeRecoveryFailure) {
		events = append(events, &Event{Kind: "control", Mode: NativeRecoveryFailedControl, Instance: state.NativeRecoveryFailure})
	}
	events = append(events, state.Control, state.OpenCodeContinuation)
	if state.Task != nil {
		events = append(events, &Event{Kind: "task", Task: state.Task.Clone()})
	}
	for _, event := range events {
		if event == nil {
			continue
		}
		packet, err := SignedPacket(*event, key)
		if err != nil {
			return nil, err
		}
		var decoder Decoder
		_, events := decoder.Feed(packet)
		result = append(result, events...)
	}
	return result, nil
}
