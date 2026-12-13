//go:build !linux && !darwin

package recovery

func digestClaudeSettingsFile(string, int64) (string, int64, bool) {
	return "", 0, false
}
