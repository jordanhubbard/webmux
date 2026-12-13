//go:build !linux

package recovery

import (
	"context"
	"os"
)

func persistCodexWriterPackage(context.Context, HostState, Activity, string) {}

func observeCodexWriter(int, string) *codexWriterProcesses { return nil }

func codexWriterExited(codexWriterProcesses, string) bool { return false }

func matchesCodexWriterJournal(codexWriterProcesses, os.FileInfo) bool { return false }
