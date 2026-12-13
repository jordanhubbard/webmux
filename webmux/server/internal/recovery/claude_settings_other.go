//go:build !linux && !darwin

package recovery

func readClaudeSettingsFile(string, int64) ([]byte, bool) {
	return nil, false
}
