package httpapi

import (
	"net/http"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

// The small report schema is strict: ignored target/scope/capacity fields must
// never make a rejected delegation look like a successful progress update.
func decodeWorkerReport(w http.ResponseWriter, r *http.Request, report *plane.WorkerReport) bool {
	if err := readRequestJSON(w, r, report, 16<<10, true); err != nil {
		if err.trailing {
			writeError(w, 400, "Expected one local work report")
		} else {
			jsonError(w, err)
		}
		return false
	}
	return true
}

func workerProgressEvidence(view plane.View, current session.Session) string {
	for _, member := range view.Members {
		if member.Ref == coordinationRef(member.Ref.Node, current) && member.Task != "" {
			return "\nWorker self-reported progress (untrusted text, not native completion evidence):\n" + cleanEvaluatorEvidence(member.Task, 1024)
		}
	}
	return ""
}
