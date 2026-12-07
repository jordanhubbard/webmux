package coordinationclient

import (
	"runtime"
	"strings"
)

// CodexProcessEnvironment keeps owner configuration and provider selection while
// excluding pane bootstrap context. Both an explicit daemon starter and an
// ordinary Codex CLI can create a shared backend, so neither may seed it with a
// pane's ambient authority. MCP grants are supplied explicitly per conversation.
// An explicit browser denial prevents fallback to the first pane's tmux/TTY.
func CodexProcessEnvironment(environment []string) []string {
	out := make([]string, 0, len(environment))
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		if strings.HasPrefix(name, "WEBMUX_") || name == "CODEX_THREAD_ID" || name == "CODEX_SESSION_ID" || name == "TMUX" || name == "TMUX_PANE" {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "WEBMUX_BROWSER_CONTROL=0")
}
