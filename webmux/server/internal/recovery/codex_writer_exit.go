package recovery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"reflect"
)

const codexWriterExitEvidence = "linux-writer-exit"

type codexProcessStamp struct {
	PID   int    `json:"pid"`
	Birth string `json:"birth"`
}

type codexWriterProcesses struct {
	Boot      *ExecutionBoot    `json:"boot"`
	Namespace string            `json:"namespace"`
	Launcher  codexProcessStamp `json:"launcher"`
	Writer    codexProcessStamp `json:"writer"`
	Device    uint64            `json:"device"`
	Inode     uint64            `json:"inode"`
}

// A package receipt binds the live writer's image to the original CLI bytes.
type codexWriterPackage struct {
	Home   string `json:"home"`
	Name   string `json:"name"`
	UID    uint32 `json:"uid"`
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
}

type codexWriterWitness struct {
	CLI       Event                `json:"cli"`
	Processes codexWriterProcesses `json:"processes"`
	Signature string               `json:"signature"`
	Package   *codexWriterPackage  `json:"package,omitempty"`
}

func (w codexWriterWitness) sign(key string) string {
	w.Signature = ""
	data, _ := json.Marshal(w)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte("webmux/codex-journal-writer/v1\x00"))
	_, _ = mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (state *HostState) recordCodexWriter(event Event, processes *codexWriterProcesses, key string) {
	if event.CLI != "codex" || event.Platform != "linux" || event.Instance == "" ||
		!ValidNativeID("codex", event.SessionID) || event.StateFile == "" {
		state.CodexWriter = nil
		return
	}
	switch event.NativeEvidence {
	case "process-state":
		if processes == nil {
			state.CodexWriter = nil
			return
		}
		witness := codexWriterWitness{CLI: event, Processes: *processes}
		if prior := state.CodexWriter; prior != nil {
			old := *prior
			old.Package, old.Signature = nil, ""
			if reflect.DeepEqual(old, witness) && hmac.Equal([]byte(prior.Signature), []byte(prior.sign(key))) {
				return
			}
		}
		witness.Signature = witness.sign(key)
		state.CodexWriter = &witness
	case "unavailable":
		// A missing descriptor does not attest death. Preserve only the
		// witness for this exact invocation so the waiting worker can check.
		event.NativeEvidence = "process-state"
		if state.CodexWriter != nil && !reflect.DeepEqual(event, state.CodexWriter.CLI) {
			state.CodexWriter = nil
		}
	default:
		state.CodexWriter = nil
	}
}

func (state HostState) exitedCodexWriterCLI(key string) *Event {
	witness, cli := state.CodexWriter, state.CLI
	if witness == nil || cli == nil || cli.Platform != "linux" || cli.CLI != "codex" ||
		(cli.NativeEvidence != "unavailable" && cli.NativeEvidence != "process-state") ||
		!state.Recording || state.Control == nil || state.Control.Mode != "waiting" ||
		state.Control.Instance == "" || state.Control.Instance == cli.Instance {
		return nil
	}
	previous := state.TaskHistory
	if previous == nil {
		previous = state.TaskCheckpoint
	}
	if previous == nil || previous.Status != "in-progress" || previous.Provider != "codex" || previous.NativeSessionID != cli.SessionID ||
		previous.SourceFile != cli.StateFile || previous.Validate() != nil || !taskHistoryAnchor(previous) ||
		!authenticTaskCheckpoint(previous, key) || !hmac.Equal([]byte(witness.Signature), []byte(witness.sign(key))) {
		return nil
	}
	verified := *cli
	verified.NativeEvidence = "process-state"
	if !reflect.DeepEqual(verified, witness.CLI) || !codexWriterExited(witness.Processes, cli.StateFile) {
		return nil
	}
	verified.NativeEvidence = codexWriterExitEvidence
	return &verified
}

func (state HostState) waitingCodexWriterCLI(key string, includeExit bool) *Event {
	if state.CodexWriter == nil || state.CLI == nil || state.Control == nil || state.Control.Mode != "waiting" {
		return nil
	}
	if includeExit {
		if verified := state.exitedCodexWriterCLI(key); verified != nil {
			return verified
		}
	}
	// An earlier live observation can outlast the terminal. While waiting,
	// only the writer's verified exit can authorize this observed invocation.
	latest := *state.CLI
	if latest.NativeEvidence == "process-state" {
		latest.NativeEvidence = "unavailable"
	}
	return &latest
}
