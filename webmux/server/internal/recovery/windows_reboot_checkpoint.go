package recovery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"reflect"
)

const rebootCheckpointEvidence = "reboot-checkpoint"

// windowsRebootCheckpoint binds an observed journal checkpoint to the exact
// CLI invocation and boot that verified it. A transient observer refusal cannot
// use this binding while the original Windows boot is still running.
type windowsRebootCheckpoint struct {
	CLI        Event  `json:"cli"`
	Checkpoint string `json:"checkpoint"`
	Signature  string `json:"signature"`
}

func (proof windowsRebootCheckpoint) sign(key string) string {
	proof.Signature = ""
	data, _ := json.Marshal(proof)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte("webmux/windows-reboot-checkpoint/v1\x00"))
	_, _ = mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (state HostState) rebootCheckpointCLI(key string, boot *ExecutionBoot) *Event {
	proof, cli, history := state.WindowsRebootCheckpoint, state.CLI, state.TaskHistory
	if proof == nil || cli == nil || cli.Platform != "windows" || cli.CLI != "codex" || cli.NativeEvidence != "unavailable" ||
		!state.Recording || state.Control == nil || state.Control.Mode != "waiting" || state.Control.Instance == "" ||
		state.Control.Instance == cli.Instance || !proof.CLI.ExecutionBoot.restartedOn(boot) ||
		state.Control.ExecutionBoot == nil || *state.Control.ExecutionBoot != *boot ||
		!authenticTaskCheckpoint(history, key) || history.Validate() != nil || !taskHistoryAnchor(history) ||
		proof.Checkpoint != history.Signature || !hmac.Equal([]byte(proof.Signature), []byte(proof.sign(key))) {
		return nil
	}
	verified := *cli
	verified.NativeEvidence = "process-state"
	if !reflect.DeepEqual(verified, proof.CLI) || verified.SessionID != history.NativeSessionID {
		return nil
	}
	verified.NativeEvidence = rebootCheckpointEvidence
	return &verified
}

func (state HostState) bindWindowsRebootCheckpoint(key string, boot *ExecutionBoot, checkpoint *TaskCheckpoint) *windowsRebootCheckpoint {
	if state.CLI == nil || state.CLI.Platform != "windows" || state.CLI.CLI != "codex" || state.CLI.Instance == "" || !boot.valid() {
		return nil
	}
	proof := windowsRebootCheckpoint{CLI: *state.CLI, Checkpoint: checkpoint.Signature}
	if state.CLI.NativeEvidence == "process-state" {
		if state.CLI.ExecutionBoot == nil || *state.CLI.ExecutionBoot != *boot {
			return nil
		}
	} else {
		if state.rebootCheckpointCLI(key, boot) == nil {
			return nil
		}
		proof.CLI = state.WindowsRebootCheckpoint.CLI
	}
	proof.Signature = proof.sign(key)
	return &proof
}
