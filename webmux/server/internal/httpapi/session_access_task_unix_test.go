//go:build unix

package httpapi

import (
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"strings"
	"testing"
)

func TestScopedNativeTaskReadsWithoutRecordingOrNativeWrites(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	path := "/session-access/v1/runtimes/codex/sessions/public-one/task"
	requireStatus(t, request(f.handler, "GET", path, "", ""), 401)
	requireStatus(t, request(f.handler, "GET", path, "", token(t, f.s, "owner")), 401)
	result := request(f.handler, "GET", path, "", f.key)
	requireStatus(t, result, 200)
	var body struct {
		Contract string `json:"contract"`
		Task     struct {
			ID   string `json:"task_id"`
			Kind string `json:"kind"`
			Goal struct {
				Tokens int `json:"tokens_used"`
			} `json:"goal"`
		} `json:"task"`
	}
	if json.Unmarshal(result.Body.Bytes(), &body) != nil || body.Contract != "webmux-native-task/v1" || body.Task.Kind != "goal" || body.Task.ID != "goal:100" || body.Task.Goal.Tokens != 123 {
		t.Fatal("native task projection missing", result.Body.String())
	}
	if result.Header().Get("Cache-Control") != "no-store" || strings.Contains(result.Body.String(), "PRIVATE_NATIVE_ORIGINAL_SCOPE") || strings.Contains(result.Body.String(), "/owned") {
		t.Fatal("private task fields escaped")
	}
	requireStatus(t, request(f.handler, "GET", path+"?path=/etc/passwd", "", f.key), 400)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/native-private/task", "", f.key), 404)
	for _, method := range f.methods() {
		switch method {
		case "initialize", "initialized", "thread/read", "thread/goal/get", "thread/turns/list", "thread/backgroundTerminals/list":
		default:
			t.Fatal("task read caused a native effect", method)
		}
	}
	admin := token(t, f.s, "owner")
	requireStatus(t, request(f.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	before := len(f.methods())
	requireStatus(t, request(f.handler, "GET", path, "", f.key), 409)
	if len(f.methods()) != before {
		t.Fatal("Terminal mode performed agent task reads")
	}
}
func TestScopedNativeTaskRevocationWithholdsEvidence(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	f.taskHook.Store(func() {
		directory, e := f.s.serverDirectory()
		if e != nil {
			t.Error(e)
			return
		}
		directory.Grants = nil
		federationConfig(t, f.s, directory)
	})
	result := request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/public-one/task", "", f.key)
	requireStatus(t, result, 503)
	if strings.Contains(result.Body.String(), "goal:100") || strings.Contains(result.Body.String(), "tokens_used") {
		t.Fatal("revoked native metadata published")
	}
}

func TestEvaluatorNativeHistoryRetainsNewestEvidenceWithinBudget(t *testing.T) {
	items := []protocol.TranscriptItem{{ID: "newest", TurnID: "turn-new", Type: "agentMessage", Text: strings.Repeat("n", 4096)}, {ID: "older", TurnID: "turn-old", Type: "agentMessage", Text: strings.Repeat("o", 4096)}}
	raw := evaluatorNativeHistory(items, 8000)
	var result evaluatorNativeWindow
	if len(raw) > 8000 || json.Unmarshal(raw, &result) != nil || len(result.Items) != 2 || result.Items[0].ID != "newest" || result.Items[1].ID != "older" || result.TruncatedItems != 2 || result.HistoryComplete {
		t.Fatal("newest native evidence discarded")
	}
}
