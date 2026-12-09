//go:build !darwin && !linux

package recovery

func newPiObserver(string, []string) *piObserver { return nil }
