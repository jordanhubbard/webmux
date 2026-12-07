package terminalbridge

import (
	"encoding/hex"
	"strings"
)

const CodexVersion = "0.174.0"

func validThread(thread string) bool {
	if len(thread) != 36 {
		return false
	}
	for _, i := range []int{8, 13, 18, 23} {
		if thread[i] != '-' {
			return false
		}
	}
	raw, err := hex.DecodeString(strings.ReplaceAll(thread, "-", ""))
	return err == nil && len(raw) == 16 && strings.ToLower(thread) == thread
}

// Native metadata is supplied by the transport, never browser tool arguments.
// It becomes a route only after the independent live CLI source agrees.
func nativeThread(meta map[string]any) (string, error) {
	thread, _ := meta["threadId"].(string)
	client, _ := meta["io.modelcontextprotocol/clientInfo"].(map[string]any)
	if client["name"] != "codex-mcp-client" || client["version"] != CodexVersion || !validThread(thread) {
		return "", ErrUnavailable
	}
	if value, ok := meta["sessionId"]; ok && value != thread {
		return "", ErrUnavailable
	}
	if raw, present := meta["x-codex-turn-metadata"]; present {
		turn, ok := raw.(map[string]any)
		if !ok || turn["thread_id"] != thread || turn["session_id"] != thread || turn["codex_version"] != CodexVersion || turn["thread_source"] != "user" {
			return "", ErrUnavailable
		}
	}
	return thread, nil
}
