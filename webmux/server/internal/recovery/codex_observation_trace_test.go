package recovery

import (
	"bytes"
	"strings"
	"testing"
)

func TestCodexObservationProgressAcceptsOnlyBoundedRecords(t *testing.T) {
	var worker bytes.Buffer
	traceCodexObservation(&worker, codexWorkerHandleTable)
	writeCodexRefusal(&worker, "descendant-handle-table", 0, 0xc0000022)
	worker.WriteString("panic: untrusted text\n")
	// Records with an unknown label, malformed codes or excessive length are dropped.
	worker.WriteString("\x1fC:\\Users\\secret 00000005 00000000\x1f")
	worker.WriteString("\x1froot-query-owner 0000000g 00000000\x1f")
	worker.WriteString("\x1f" + strings.Repeat("a", 2*codexRefusalLimit) + "\x1f")

	var progress codexObservationProgress
	// Deliver one byte at a time: pipe reads may split records anywhere.
	for _, b := range worker.Bytes() {
		if _, err := progress.Write([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := progress.summary(), "phase=handle-table refusal=descendant-handle-table win32=0 ntstatus=0xc0000022"; got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}

func TestCodexObservationRefusalLabelsUnknownOperation(t *testing.T) {
	var worker bytes.Buffer
	writeCodexRefusal(&worker, "C:\\private\\path", 5, 0)
	var progress codexObservationProgress
	_, _ = progress.Write(worker.Bytes())
	if got := progress.summary(); got != "phase=worker-start refusal=unlabeled win32=5 ntstatus=0x0" {
		t.Fatalf("summary = %q", got)
	}
}

func TestCodexObservationProgressWithoutRefusalReportsPhaseOnly(t *testing.T) {
	var worker bytes.Buffer
	traceCodexObservation(&worker, codexWorkerFileName)
	var progress codexObservationProgress
	_, _ = progress.Write(worker.Bytes())
	if got := progress.summary(); got != "phase=file-name" {
		t.Fatalf("summary = %q", got)
	}
}
