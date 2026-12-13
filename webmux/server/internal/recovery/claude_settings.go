package recovery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

var (
	errClaudePermissionModeChanged = errors.New("Claude permission mode changed during the original session. Recover manually.")
	errClaudeSettingsChanged       = errors.New("Claude settings files changed or could not be verified. Recover manually.")
)

func validClaudePermissionMode(mode string) bool {
	switch mode {
	case "default", "plan", "acceptEdits", "auto", "dontAsk", "bypassPermissions":
		return true
	default:
		return false
	}
}

// Hash the documented user and repository settings files. Capture the
// ancestors as candidates because the native project can be above the cwd.
func claudeSettingsDigest(cwd string) string {
	if !filepath.IsAbs(cwd) {
		return ""
	}
	config := os.Getenv("CLAUDE_CONFIG_DIR")
	if config == "" {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return ""
		}
		config = filepath.Join(home, ".claude")
	}
	if !filepath.IsAbs(config) {
		return ""
	}
	paths := []string{filepath.Join(config, "settings.json")}
	for directory := filepath.Clean(cwd); ; directory = filepath.Dir(directory) {
		paths = append(paths,
			filepath.Join(directory, ".claude", "settings.json"),
			filepath.Join(directory, ".claude", "settings.local.json"))
		if filepath.Dir(directory) == directory {
			break
		}
		if len(paths) > 128 {
			return ""
		}
	}
	files := make(map[string]string, len(paths))
	var remaining int64 = 2 << 20
	for _, path := range paths {
		if _, exists := files[path]; exists {
			continue
		}
		sum, used, ok := digestClaudeSettingsFile(path, remaining)
		if !ok {
			return ""
		}
		files[path] = sum
		remaining -= used
	}
	data, _ := json.Marshal(files)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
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
		expected := claudeSettingsProof(key, hostSession, task.NativeSessionID, task.TaskID, claudeSettingsDigest(activity.Cwd))
		if !hmac.Equal([]byte(task.ClaudeSettingsProof), []byte(expected)) {
			return errClaudeSettingsChanged
		}
	}
	return nil
}
