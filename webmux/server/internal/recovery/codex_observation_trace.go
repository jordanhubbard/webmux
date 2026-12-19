package recovery

import (
	"fmt"
	"io"
	"strconv"
)

const codexObservationDiagnostics = "WEBMUX_DIAGNOSTICS_CODEX_FILES"

type codexObservationPhase byte

const (
	codexWorkerStart codexObservationPhase = iota
	codexWorkerRequest
	codexWorkerSessionsRoot
	codexWorkerProcessSnapshot
	codexWorkerProcessIdentity
	codexWorkerHandleTable
	codexWorkerDuplicate
	codexWorkerFileType
	codexWorkerFileName
	codexWorkerPublish
)

const (
	codexPhaseMarker   = '\x1e'
	codexRefusalMarker = '\x1f'
	// Operation label plus two fixed-width hexadecimal native codes.
	codexRefusalLimit = 64
)

var codexObservationPhaseNames = [...]string{
	"worker-start", "request", "sessions-root", "process-snapshot", "process-identity",
	"handle-table", "duplicate", "file-type", "file-name", "publish",
}

// codexRefusalOperations is the closed set of labels the worker may report.
// The parent accepts nothing else, so helper stderr cannot inject text.
var codexRefusalOperations = func() map[string]bool {
	labels := map[string]bool{}
	for _, label := range []string{
		"request", "result", "sessions-root", "file-object-type", "current-process-user",
		"process-snapshot", "process-enumeration", "process-enumeration-limit",
		"process-limit", "process-cycle", "path-limit", "scan-exited",
		"duplicate-file-metadata", "file-handle-type", "disk-handle-name",
	} {
		labels[label] = true
	}
	for _, scope := range []string{"root", "descendant"} {
		labels["open-"+scope+"-query"] = true
		labels["open-"+scope+"-process"] = true
		for _, suffix := range []string{
			"query-times", "query-wait", "query-exited", "query-earlier-birth", "query-changed-birth",
			"query-parent", "query-owner", "query-foreign-owner",
			"process-identity", "process-parent", "process-user", "process-foreign-owner", "handle-table",
		} {
			labels[scope+"-"+suffix] = true
		}
	}
	return labels
}()

func writeCodexRefusal(w io.Writer, operation string, win32, status uint32) {
	if !codexRefusalOperations[operation] {
		operation = "unlabeled"
	}
	_, _ = fmt.Fprintf(w, "%c%s %08x %08x%c", codexRefusalMarker, operation, win32, status, codexRefusalMarker)
}

func traceCodexObservation(w io.Writer, phase codexObservationPhase) {
	if w != nil {
		_, _ = w.Write([]byte{codexPhaseMarker, byte('0' + phase)})
	}
}

// traceCodexRefusal reports only a fixed operation label and the numeric
// Win32/NTSTATUS codes. Paths, users, PIDs and error text never leave the worker.
// Retain only the last recognized phase and refusal. Child stderr can also
// contain error text, which must not enter the terminal log through the
// diagnostic.
type codexObservationProgress struct {
	last    codexObservationPhase
	found   bool
	record  []byte
	reading bool
	refusal string
	win32   uint32
	status  uint32
}

func (p *codexObservationProgress) Write(data []byte) (int, error) {
	for _, b := range data {
		if p.reading {
			if b == codexRefusalMarker {
				p.reading = false
				p.acceptRefusal(p.record)
				p.record = p.record[:0]
				continue
			}
			if len(p.record) >= codexRefusalLimit {
				p.reading, p.record = false, p.record[:0]
			} else {
				p.record = append(p.record, b)
			}
			continue
		}
		if b == codexRefusalMarker {
			p.reading, p.found = true, false
			continue
		}
		if p.found && b >= '0' && int(b-'0') < len(codexObservationPhaseNames) {
			p.last = codexObservationPhase(b - '0')
		}
		p.found = b == codexPhaseMarker
	}
	return len(data), nil
}

func (p *codexObservationProgress) acceptRefusal(record []byte) {
	// "<label> <8 hex> <8 hex>"
	if len(record) < 19 || record[len(record)-18] != ' ' || record[len(record)-9] != ' ' {
		return
	}
	label := string(record[:len(record)-18])
	if label != "unlabeled" && !codexRefusalOperations[label] {
		return
	}
	win32, err1 := strconv.ParseUint(string(record[len(record)-17:len(record)-9]), 16, 32)
	status, err2 := strconv.ParseUint(string(record[len(record)-8:]), 16, 32)
	if err1 != nil || err2 != nil {
		return
	}
	p.refusal, p.win32, p.status = label, uint32(win32), uint32(status)
}

func (p *codexObservationProgress) summary() string {
	text := "phase=" + codexObservationPhaseNames[p.last]
	if p.refusal != "" {
		text += fmt.Sprintf(" refusal=%s win32=%d ntstatus=%#x", p.refusal, p.win32, p.status)
	}
	return text
}
