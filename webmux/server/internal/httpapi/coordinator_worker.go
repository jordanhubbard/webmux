package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

// The small report schema is strict: ignored target/scope/capacity fields must
// never make a rejected delegation look like a successful progress update.
func decodeWorkerReport(w http.ResponseWriter, r *http.Request, report *plane.WorkerReport) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(report); err != nil {
		jsonError(w, err)
		return false
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		writeError(w, 400, "Expected one local work report")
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
