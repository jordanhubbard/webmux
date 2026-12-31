package recovery

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

const claudeTaskObservationVersion = "2.1.341"

// Only verified interactive hook and journal pairs may publish task observations.
func claudeTaskHooksSupported(platform, architecture, version string) bool {
	release, _, _ := strings.Cut(version, " ")
	if release == claudeTaskObservationVersion {
		return true
	}
	switch platform {
	case "darwin":
		return architecture == "arm64" && release == "2.1.345"
	case "linux":
		return architecture == "amd64" && release == "2.1.346" ||
			(architecture == "amd64" || architecture == "arm64") && release == "2.1.347"
	default:
		return false
	}
}

type claudeSessionObservation struct {
	Quiescent      bool   `json:"quiescent,omitempty"`
	Event          string `json:"hook_event_name"`
	SessionID      string `json:"session_id"`
	Transcript     string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	Source         string `json:"source"`
	AgentID        string `json:"agent_id"`
	PromptID       string `json:"prompt_id"`
	Reason         string `json:"reason"`
	Via            string `json:"via"`
	PermissionMode string `json:"permission_mode,omitempty"`

	transportProof string
	settingsProof  string
}

type claudeHookMessage struct {
	Token            string                   `json:"token"`
	Observation      claudeSessionObservation `json:"observation"`
	TransportWitness string                   `json:"transport_witness,omitempty"`
}

type claudeObserver struct {
	hooks           map[string]any
	endpoint, token string
	pin             func(int)
	start           func(int)
	close           func()
	observations    chan claudeSessionObservation
	recordTurn      func(claudeSessionObservation) bool
	attestTransport func(claudeSessionObservation, string) string
}

func claudeHookSettings(version string, command map[string]any) map[string]any {
	handler := []map[string]any{command}
	hooks := map[string]any{"SessionStart": []map[string]any{{"hooks": handler}}}
	if claudeTaskHooksSupported(runtime.GOOS, runtime.GOARCH, version) {
		hooks["UserPromptSubmit"] = []map[string]any{{"hooks": handler}}
		hooks["Stop"] = []map[string]any{{"hooks": handler}}
		hooks["Interrupt"] = []map[string]any{{"matcher": "user", "hooks": handler}}
	}
	return hooks
}

func (o *claudeObserver) receive(conn io.ReadWriter, binding *claudeSessionObservation, authenticate func() bool) {
	var message claudeHookMessage
	if json.NewDecoder(io.LimitReader(conn, 32<<10)).Decode(&message) != nil ||
		subtle.ConstantTimeCompare([]byte(message.Token), []byte(o.token)) != 1 ||
		!message.Observation.valid() || !authenticate() {
		return
	}
	observation := message.Observation
	if observation.Event == "SessionStart" {
		select {
		case o.observations <- observation:
			*binding = observation
			_, _ = conn.Write([]byte{1})
		default:
			*binding = claudeSessionObservation{}
		}
		return
	}
	if o.recordTurn == nil || observation.SessionID != binding.SessionID ||
		observation.Cwd != binding.Cwd || observation.Transcript != binding.Transcript {
		return
	}
	if observation.Event == "UserPromptSubmit" && o.attestTransport != nil {
		observation.transportProof = o.attestTransport(observation, message.TransportWitness)
	}
	if o.recordTurn(observation) {
		_, _ = conn.Write([]byte{1})
	}
}

// A WebMux recovery action opens the saved conversation for review. The
// native option can otherwise submit a turn even when no prompt was supplied.
func claudeLaunchArgs(args []string, observer *claudeObserver, reviewing bool) []string {
	if observer == nil && !reviewing {
		return args
	}
	settings := make(map[string]any, 2)
	if observer != nil {
		settings["hooks"] = observer.hooks
	}
	if reviewing {
		settings["env"] = map[string]string{"CLAUDE_CODE_RESUME_INTERRUPTED_TURN": "0"}
	}
	encoded, _ := json.Marshal(settings)
	return append([]string{"--settings", string(encoded)}, args...)
}

func claudeHookEligible(version string, args []string) bool {
	fields := strings.Fields(version)
	if len(fields) == 0 || os.Getenv("CLAUDE_CODE_SAFE_MODE") != "" {
		return false
	}
	switch fields[0] {
	case "2.1.322", "2.1.326", claudeTaskObservationVersion:
	default:
		if !claudeReviewCommandSupported(runtime.GOOS, runtime.GOARCH, version) {
			return false
		}
	}
	for _, arg := range args {
		key, _, _ := strings.Cut(arg, "=")
		switch key {
		case "--safe-mode", "--bare", "--settings", "--setting-sources", "--print", "-p", "--agent":
			return false
		}
	}
	return true
}

// These interactive CLI versions handle /resume as a startup command. The
// native --resume flag can submit an interrupted turn under managed settings.
func claudeReviewCommandSupported(platform, architecture, version string) bool {
	release, _, _ := strings.Cut(version, " ")
	switch platform {
	case "linux":
		return release == "2.1.326" || release == claudeTaskObservationVersion ||
			(architecture == "amd64" && release == "2.1.337") ||
			((architecture == "amd64" || architecture == "arm64") && (release == "2.1.346" || release == "2.1.347")) ||
			(architecture == "arm64" && (release == "2.1.333" || release == "2.1.345" || release == "2.1.358"))
	case "darwin":
		return release == "2.1.326" || release == claudeTaskObservationVersion ||
			(architecture == "arm64" && (release == "2.1.327" || release == "2.1.345"))
	case "windows":
		return (architecture == "amd64" || architecture == "arm64") && release == claudeTaskObservationVersion
	default:
		return false
	}
}

func (o claudeSessionObservation) confirmsReview(id, cwd string) bool {
	return o.Source == "resume" && o.SessionID == id && o.valid() &&
		o.Event == "SessionStart" && sameDirectory(o.Cwd, cwd) &&
		claudeObservedStateFile(id, cwd, o.Transcript) != ""
}

func (o claudeSessionObservation) valid() bool {
	if o.AgentID != "" || !ValidNativeID("claude", o.SessionID) || !filepath.IsAbs(o.Cwd) || !filepath.IsAbs(o.Transcript) {
		return false
	}
	switch o.Event {
	case "SessionStart":
		switch o.Source {
		case "startup", "resume", "clear", "compact", "fork":
		default:
			return false
		}
	case "UserPromptSubmit", "Stop":
		if !validTaskID(o.PromptID) {
			return false
		}
	case "Interrupt":
		if !validTaskID(o.PromptID) || o.Source != "user" || o.Reason != "stop" || o.Via != "terminal" {
			return false
		}
	default:
		return false
	}
	for _, value := range []string{o.Cwd, o.Transcript} {
		if len(value) > 4096 || strings.ContainsFunc(value, unicode.IsControl) {
			return false
		}
	}
	return true
}

// This command is invoked only by the scoped native hook. It writes no stdout
// (which Claude would interpret as model context), and a recording failure must
// never block the native CLI. The receiver authenticates the per-launch token
// and the calling process's ancestry independently of these JSON fields.
func ClaudeSessionHook(args []string, input io.Reader) error {
	if len(args) != 2 || len(args[0]) > 4096 || len(args[1]) != 32 {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(input, (32<<10)+1))
	if err != nil || len(data) > 32<<10 {
		return nil
	}
	var inputFields struct {
		claudeSessionObservation
		BackgroundTasks []json.RawMessage `json:"background_tasks"`
		SessionCrons    []json.RawMessage `json:"session_crons"`
	}
	if json.Unmarshal(data, &inputFields) != nil {
		return nil
	}
	observation := inputFields.claudeSessionObservation
	observation.Quiescent = observation.Event == "Stop" &&
		inputFields.BackgroundTasks != nil && len(inputFields.BackgroundTasks) == 0 &&
		inputFields.SessionCrons != nil && len(inputFields.SessionCrons) == 0
	if !observation.valid() {
		return nil
	}
	conn, err := dialClaudeHook(args[0])
	if err != nil {
		return nil
	}
	defer conn.Close()
	message := claudeHookMessage{Token: args[1], Observation: observation}
	if observation.Event == "UserPromptSubmit" {
		message.TransportWitness = readClaudeTransportInputs(os.LookupEnv).witness(args[1], observation)
	}
	if json.NewEncoder(conn).Encode(message) != nil {
		return nil
	}
	var ack [1]byte
	_, _ = io.ReadFull(conn, ack[:])
	return nil
}

func observeClaudeSession(event *Event, observation claudeSessionObservation, originalCwd, reviewID string) bool {
	if observation.Event != "SessionStart" || !observation.valid() {
		return false
	}
	// An interactive /resume first starts an empty conversation. Its startup
	// hook can arrive after the saved conversation's authenticated resume hook.
	if reviewID != "" && observation.Source == "startup" && observation.SessionID != reviewID {
		return false
	}
	if !sameDirectory(observation.Cwd, originalCwd) {
		// Relative invocation roots and cross-project policy need separate recovery
		// validation. Retain the last known conversation only as a manual choice.
		event.NativeEvidence = "unavailable"
		return false
	}
	event.SessionID, event.StateFile, event.NativeEvidence = observation.SessionID, "", "native-hook"
	event.StateFile = claudeObservedStateFile(observation.SessionID, originalCwd, observation.Transcript)
	return true
}

func claudeObservedStateFile(id, cwd, expected string) string {
	verified := claudeStateFile(id, cwd)
	if verified != "" {
		left, e1 := os.Stat(verified)
		right, e2 := os.Stat(expected)
		if e1 == nil && e2 == nil && os.SameFile(left, right) {
			return verified
		}
	}
	return ""
}
