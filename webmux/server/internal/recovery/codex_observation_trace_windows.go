//go:build windows

package recovery

import "io"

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

const codexPhaseMarker = '\x1e'

var codexObservationPhaseNames = [...]string{
	"worker-start", "request", "sessions-root", "process-snapshot", "process-identity",
	"handle-table", "duplicate", "file-type", "file-name", "publish",
}

func traceCodexObservation(w io.Writer, phase codexObservationPhase) {
	if w != nil {
		_, _ = w.Write([]byte{codexPhaseMarker, byte('0' + phase)})
	}
}

// Retain only the last recognized phase. Child stderr can also contain error
// text, which must not enter the terminal log through the diagnostic.
type codexObservationProgress struct {
	last  codexObservationPhase
	found bool
}

func (p *codexObservationProgress) Write(data []byte) (int, error) {
	for _, b := range data {
		if p.found && b >= '0' && int(b-'0') < len(codexObservationPhaseNames) {
			p.last = codexObservationPhase(b - '0')
		}
		p.found = b == codexPhaseMarker
	}
	return len(data), nil
}
