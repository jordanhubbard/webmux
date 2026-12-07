//go:build !linux && !darwin

package coordination

// Unsupported filesystem identity is unknown, never proof that the home disk
// measurement describes the worker's source directory.
func sameWorkFilesystem(worktree, home string) bool { return false }
