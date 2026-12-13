package recovery

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

var (
	errClaudePermissionModeChanged = errors.New("Claude permission mode changed during the original session. Recover manually.")
	errClaudeSettingsChanged       = errors.New("Claude settings files changed or could not be verified. Recover manually.")
	errClaudeDynamicPolicy         = errors.New("Claude managed policy is computed by a helper. Recover manually.")
)

func validClaudePermissionMode(mode string) bool {
	switch mode {
	case "default", "plan", "acceptEdits", "auto", "dontAsk", "bypassPermissions":
		return true
	default:
		return false
	}
}

type claudeSettingsInputs struct {
	digest       string
	policyHelper bool
}

// Sample file inputs without claiming to observe MDM or server-managed policy.
func readClaudeSettingsInputs(cwd string, argv []string) claudeSettingsInputs {
	options, err := claudeResumeOptions(argv)
	if err != nil {
		return claudeSettingsInputs{}
	}
	directories := claudePluginDirectories(options)
	switch runtime.GOOS {
	case "linux":
		return readClaudeSettingsFileInputs(cwd, "/etc/claude-code", directories)
	case "darwin":
		return readClaudeSettingsFileInputs(cwd, "/Library/Application Support/ClaudeCode", directories)
	default:
		return claudeSettingsInputs{}
	}
}

func readClaudeSettingsFileInputs(cwd, managed string, pluginDirs []string) claudeSettingsInputs {
	if !filepath.IsAbs(cwd) {
		return claudeSettingsInputs{}
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return claudeSettingsInputs{}
	}
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	if config == "" {
		config = filepath.Join(home, ".claude")
	}
	if !filepath.IsAbs(config) {
		return claudeSettingsInputs{}
	}
	managedPaths, ok := claudeManagedSettingsPaths(managed)
	if !ok {
		return claudeSettingsInputs{}
	}
	paths := append(slices.Clone(managedPaths), filepath.Join(config, "settings.json"))
	// The native project root can be above the launch directory.
	for directory := filepath.Clean(cwd); ; directory = filepath.Dir(directory) {
		paths = append(paths,
			filepath.Join(directory, ".claude", "settings.json"),
			filepath.Join(directory, ".claude", "settings.local.json"),
			filepath.Join(directory, ".mcp.json"))
		if filepath.Dir(directory) == directory {
			break
		}
		if len(paths) > 128 {
			return claudeSettingsInputs{}
		}
	}
	files := make(map[string]string, len(paths))
	var remaining int64 = 2 << 20
	policyHelper := false
	for i, path := range paths {
		if _, exists := files[path]; exists {
			continue
		}
		data, ok := readClaudeSettingsFile(path, remaining)
		if !ok {
			return claudeSettingsInputs{}
		}
		if data == nil {
			files[path] = ""
			continue
		}
		if i < len(managedPaths) && path != filepath.Join(managed, "managed-mcp.json") {
			managedSettings := bytes.TrimSpace(data)
			var policy struct {
				Helper json.RawMessage `json:"policyHelper"`
			}
			if len(managedSettings) != 0 && (managedSettings[0] != '{' || json.Unmarshal(managedSettings, &policy) != nil) {
				return claudeSettingsInputs{}
			}
			if len(policy.Helper) != 0 && !bytes.Equal(policy.Helper, []byte("null")) {
				policyHelper = true
			}
		}
		digest := sha256.Sum256(data)
		files[path] = hex.EncodeToString(digest[:])
		remaining -= int64(len(data))
	}
	for _, path := range []string{filepath.Join(config, ".claude.json"), filepath.Join(home, ".claude.json")} {
		if _, exists := files[path]; exists {
			continue
		}
		data, ok := readClaudeSettingsFile(path, remaining)
		if !ok {
			return claudeSettingsInputs{}
		}
		projectMCP, ok := claudeMCPConfig(data)
		if !ok {
			return claudeSettingsInputs{}
		}
		digest := sha256.Sum256(projectMCP)
		files[path] = hex.EncodeToString(digest[:])
		remaining -= int64(len(data))
	}
	current, ok := claudeManagedSettingsPaths(managed)
	if !ok || !slices.Equal(managedPaths, current) {
		return claudeSettingsInputs{}
	}
	plugins := claudePluginInputDigest(config, home, cwd, pluginDirs)
	if plugins == "" {
		return claudeSettingsInputs{}
	}
	data, _ := json.Marshal(struct {
		Files   map[string]string
		Plugins string
	}{files, plugins})
	digest := sha256.Sum256(data)
	return claudeSettingsInputs{digest: hex.EncodeToString(digest[:]), policyHelper: policyHelper}
}

// Claude rewrites the profile for unrelated session activity. Retain only
// known MCP declarations and local trust/approval choices in this proof.
func claudeMCPConfig(data []byte) ([]byte, bool) {
	type settings map[string]json.RawMessage
	var config settings
	if data != nil && (json.Unmarshal(data, &config) != nil || config == nil) {
		return nil, false
	}
	filter := func(src settings) settings {
		mcp := make(settings)
		for _, key := range []string{
			"mcpServers", "enabledMcpjsonServers", "disabledMcpjsonServers",
			"enableAllProjectMcpServers", "enabledMcpServers", "disabledMcpServers",
			"hasTrustDialogAccepted",
		} {
			if value, present := src[key]; present {
				mcp[key] = value
			}
		}
		return mcp
	}
	observed := filter(config)
	if value := config["projects"]; value != nil {
		var projects map[string]settings
		if json.Unmarshal(value, &projects) != nil {
			return nil, false
		}
		entries := make(map[string]settings)
		for name, project := range projects {
			if selected := filter(project); len(selected) != 0 {
				entries[name] = selected
			}
		}
		if len(entries) != 0 {
			observed["projects"], _ = json.Marshal(entries)
		}
	}
	proof, _ := json.Marshal(observed)
	return proof, true
}

func claudeManagedSettingsPaths(directory string) ([]string, bool) {
	paths := []string{filepath.Join(directory, "managed-settings.json"), filepath.Join(directory, "managed-mcp.json")}
	dropins := filepath.Join(directory, "managed-settings.d")
	observed, err := os.Lstat(dropins)
	if os.IsNotExist(err) {
		return paths, true
	}
	if err != nil || !observed.IsDir() {
		return nil, false
	}
	parent, err := os.Open(dropins)
	if err != nil {
		return nil, false
	}
	defer parent.Close()
	opened, err := parent.Stat()
	if err != nil || !os.SameFile(observed, opened) {
		return nil, false
	}
	const maxEntries = 128
	entries, err := parent.ReadDir(maxEntries + 1)
	if (err != nil && err != io.EOF) || len(entries) > maxEntries {
		return nil, false
	}
	current, err := os.Lstat(dropins)
	if err != nil || !os.SameFile(opened, current) || !opened.ModTime().Equal(current.ModTime()) {
		return nil, false
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		paths = append(paths, filepath.Join(dropins, name))
	}
	slices.Sort(paths[2:])
	return paths, true
}

func claudeSettingsProof(key, hostSession, nativeSession, task, digest string) string {
	if key == "" || hostSession == "" || digest == "" {
		return ""
	}
	return workSourceMAC(key, []string{"webmux/claude-settings-checkpoint/v1", hostSession, nativeSession, task, digest})
}

func verifyClaudePolicyInputs(hostSession, key string, activity Activity, task *TaskCheckpoint) error {
	if task.ClaudePermissionMode != "" {
		options, err := claudeResumeOptions(activity.Argv)
		if err != nil {
			return errClaudeLaunchPolicy
		}
		for i, option := range options {
			if option != "--permission-mode" {
				continue
			}
			mode := options[i+1]
			if mode == "manual" {
				mode = "default"
			}
			if mode != task.ClaudePermissionMode {
				return errClaudePermissionModeChanged
			}
		}

	}
	if task.ClaudeSettingsProof != "" {
		inputs := readClaudeSettingsInputs(activity.Cwd, activity.Argv)
		expected := claudeSettingsProof(key, hostSession, task.NativeSessionID, task.TaskID, inputs.digest)
		if !hmac.Equal([]byte(task.ClaudeSettingsProof), []byte(expected)) {
			return errClaudeSettingsChanged
		}
		if inputs.policyHelper {
			return errClaudeDynamicPolicy
		}
	}
	return nil
}
