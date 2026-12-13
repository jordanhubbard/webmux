//go:build !linux

package recovery

import (
	"context"
	"os"
)

func persistCodexWriterPackage(context.Context, HostState, Activity, string) *codexWriterPackage {
	return nil
}
func repairCodexWriterPackage(context.Context, HostState, string, preparedAction) error { return nil }

func observeCodexWriter(int, string) *codexWriterProcesses { return nil }

func codexWriterExited(codexWriterProcesses, string) bool { return false }

func matchesCodexWriterJournal(codexWriterProcesses, os.FileInfo) bool { return false }
