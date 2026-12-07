package terminalbridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
)

// LaunchPrefix is independent of coordinator enrollment. Explicit MCP, profile,
// remote or tool restrictions belong to the owner and disable automatic setup.
// The caller checks the untouched owner arguments, before other integrations.
func LaunchPrefix(version, helper, file string, args []string) []string {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || version != "codex-cli 0.174.0" || !filepath.IsAbs(helper) {
		return nil
	}
	if _, err := load(file); err != nil {
		return nil
	}
	for i, arg := range args {
		if strings.HasPrefix(arg, "-p") && !strings.HasPrefix(arg, "--") {
			return nil
		}
		if arg == "--" {
			break
		}
		key, value, assigned := strings.Cut(arg, "=")
		if strings.HasPrefix(arg, "-c") && arg != "-c" && !strings.HasPrefix(arg, "-c=") {
			key, value, assigned = "-c", arg[2:], true
		}
		switch key {
		case "--safe-mode", "--bare", "--restricted", "--strict-mcp-config", "--mcp-config", "--remote", "--remote-auth-token-env", "--profile", "-p", "--tools", "--enable", "--disable":
			return nil
		}
		if key == "-c" || key == "--config" {
			if !assigned && i+1 < len(args) {
				value = args[i+1]
			}
			value = strings.TrimSpace(value)
			if strings.HasPrefix(value, "mcp_servers") || strings.HasPrefix(value, "features.") {
				return nil
			}
		}
	}
	digest := sha256.Sum256([]byte(file))
	name := "webmux_terminal_" + hex.EncodeToString(digest[:6])
	command, _ := json.Marshal(helper)
	location, _ := json.Marshal(file)
	return []string{"-c", "mcp_servers." + name + ".command=" + string(command), "-c", "mcp_servers." + name + ".args=[\"--terminal-mcp\"]", "-c", "mcp_servers." + name + ".env={" + FileEnv + "=" + string(location) + "}", "-c", "mcp_servers." + name + ".enabled=true"}
}
