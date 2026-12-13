package recovery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
)

type claudeTurnReceipt struct {
	Instance       string `json:"instance"`
	SessionID      string `json:"session_id"`
	Cwd            string `json:"cwd"`
	PromptID       string `json:"prompt_id"`
	Interrupted    bool   `json:"interrupted"`
	Quiescent      bool   `json:"quiescent,omitempty"`
	Event          string `json:"event,omitempty"`
	TransportProof string `json:"transport_proof,omitempty"`
	PermissionMode string `json:"permission_mode,omitempty"`
	SettingsProof  string `json:"settings_proof,omitempty"`
	Signature      string `json:"signature,omitempty"`
}

func (r claudeTurnReceipt) sign(key string) string {
	r.Signature = ""
	data, _ := json.Marshal(r)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte("webmux/claude-turn/v1\x00"))
	_, _ = mac.Write(data)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (r claudeTurnReceipt) binds(a Activity, key string) bool {
	return r.Instance == a.ShellInstance && r.SessionID == a.NativeSessionID && r.Cwd == a.Cwd &&
		validTaskID(r.PromptID) && hmac.Equal([]byte(r.Signature), []byte(r.sign(key)))
}

// The observer calls this only after authenticating the hook's peer and
// matching it to its last SessionStart. Capture only a prompt identifier and
// whether the turn was interrupted or the stop hook saw no registered work.
// The native prompt hook can also attest the explicitly host-managed route.
func recordClaudeTurn(id, key, instance, cwd string, event claudeSessionObservation) bool {
	if id == "" || key == "" || instance == "" || event.Event == "SessionStart" ||
		!event.valid() || !sameDirectory(event.Cwd, cwd) {
		return false
	}
	receipt := claudeTurnReceipt{
		Instance: instance, SessionID: event.SessionID, Cwd: cwd,
		PromptID: event.PromptID, Interrupted: event.Event == "Interrupt",
		Quiescent: event.Event == "Stop" && event.Quiescent,
		Event:     event.Event,
	}
	if event.Event == "UserPromptSubmit" {
		if validBootDigest(event.transportProof) {
			receipt.TransportProof = event.transportProof
		}
		if validClaudePermissionMode(event.PermissionMode) {
			receipt.PermissionMode = event.PermissionMode
		}
		if validBootDigest(event.settingsProof) {
			receipt.SettingsProof = event.settingsProof
		}
	}
	stored := false
	_, err := updateHostStateWithDurability(id, key, false, true, func(state *HostState) error {
		if !state.Recording || state.CLI == nil || state.CLI.CLI != "claude" || state.CLI.Instance != instance {
			return nil
		}
		version, _, _ := strings.Cut(state.CLI.Version, " ")
		if version != claudeTaskObservationVersion {
			return nil
		}
		if event.Event != "UserPromptSubmit" {
			previous := state.ClaudeTurn
			if previous == nil || previous.PromptID != receipt.PromptID || previous.SessionID != receipt.SessionID ||
				previous.Instance != instance || previous.Cwd != cwd || previous.Interrupted && event.Event == "Stop" ||
				!hmac.Equal([]byte(previous.Signature), []byte(previous.sign(key))) {
				return nil
			}
		}
		receipt.Signature = receipt.sign(key)
		state.ClaudeTurn = &receipt
		stored = true
		return nil
	})
	return err == nil && stored
}
