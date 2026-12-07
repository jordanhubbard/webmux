//go:build !darwin && !linux

package terminalbridge

import "os"

func owned(os.FileInfo) bool         { return false }
func protectedDirectory(string) bool { return false }
