//go:build !darwin && !linux && !windows

package recovery

func newClaudeObserver(string, []string) *claudeObserver { return nil }
