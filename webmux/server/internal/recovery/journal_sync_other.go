//go:build !linux && !darwin && !windows

package recovery

import (
	"context"
	"os"
)

func syncNativeJournal(context.Context, *os.Root, string, *os.File, os.FileInfo) error {
	// Platform-specific publication is qualified separately.
	return nil
}
