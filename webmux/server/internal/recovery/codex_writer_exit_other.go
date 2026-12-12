//go:build !linux

package recovery

import "os"

func observeCodexWriter(int, string) *codexWriterProcesses { return nil }

func codexWriterExited(codexWriterProcesses, string) bool { return false }

func matchesCodexWriterJournal(codexWriterProcesses, os.FileInfo) bool { return false }
