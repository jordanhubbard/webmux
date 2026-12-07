//go:build unix

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

func TestScopedWorkRequestDerivesOnlyOwnNativeParentWithoutDispatch(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	sourceServer, _, p, original, _ := taskAdoptionFixture(t)
	if err := f.s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	f.s.sessions = sourceServer.sessions
	f.taskCwd.Store(p.repo)
	f.profile.AllowMessages = true
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	nativeID := "cadc08a9-0d73-4b44-af10-084a60b44f5b"
	admin := token(t, f.s, "owner")
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/task-authorities", directoryJSON(map[string]any{"session_id": "codex:" + nativeID, "authority_server_id": "local"}), admin), 200)
	plain := f.s.CoordinationAgentHandler()
	agent := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(coordinationclient.WorkerInstanceHeader, strings.Repeat("a", 32))
		plain.ServeHTTP(w, r)
	})
	listener := httptest.NewServer(agent)
	defer listener.Close()
	f.s.EnableSessionCoordination(listener.URL)
	node, _ := f.s.coordinationNode()
	snapshots, err := f.s.coordinationSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	inputs := f.s.coordinationInputs(node, snapshots)
	if len(inputs) != 1 {
		t.Fatal(inputs)
	}
	if err = f.s.sessionCoord.service.Sync(node, inputs); err != nil {
		t.Fatal(err)
	}
	capability, err := f.s.sessionCoord.service.Provision(node, inputs[0])
	if err != nil {
		t.Fatal(err)
	}
	input := plane.WorkRequest{Key: "independent-own-review", Scope: "Review one independent case and return evidence; preserve original mandatory validation.", Needs: plane.WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1000, MemoryBytes: 1 << 30}}
	body := directoryJSON(input)
	requireStatus(t, request(plain, "POST", "/work/request", body, capability), 409)
	response := request(agent, "POST", "/work/request", body, capability)
	requireStatus(t, response, 200)
	var receipt plane.WorkRequestReceipt
	if err = json.Unmarshal(response.Body.Bytes(), &receipt); err != nil || coordinationclient.WorkRequestReceiptError(input, receipt) != nil || receipt.State != "proposed" {
		t.Fatal(receipt, err)
	}
	repeat := request(agent, "POST", "/work/request", body, capability)
	requireStatus(t, repeat, 200)
	if repeat.Body.String() != response.Body.String() {
		t.Fatal("retry changed proposal")
	}
	for _, field := range []string{"parent_scope", "worker", "owner", "context_sha256", "native_session", "execution_host", "worktree"} {
		if strings.Contains(response.Body.String(), `"`+field+`"`) {
			t.Fatal("scoped receipt leaked placement details", field)
		}
	}
	inventory, err := f.s.sessionCoord.service.WorkInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Assignments) != 1 || inventory.Assignments[0].ParentNativeSession != nativeID || inventory.Assignments[0].Worker != nil {
		t.Fatal(inventory, err)
	}
	// A source can inspect its requested work while independently editing its
	// own tree. Reading a result does not admit execution or accept a report.
	resultBody := directoryJSON(plane.WorkResultQuery{Key: input.Key})
	dirty := filepath.Join(p.repo, "source-in-progress.txt")
	if err = os.WriteFile(dirty, []byte("independent parent edits"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(dirty) })
	read := request(agent, "POST", "/work/result", resultBody, capability)
	requireStatus(t, read, 200)
	var sourceResult plane.WorkSourceResult
	if err = json.Unmarshal(read.Body.Bytes(), &sourceResult); err != nil || coordinationclient.SourceResultError(input.Key, sourceResult) != nil || sourceResult.State != "proposed" || sourceResult.NativeStopped || sourceResult.ExecutionAdmission {
		t.Fatal(sourceResult, err)
	}
	for _, field := range []string{"worker", "owner", "native_session", "worktree", "parent_scope"} {
		if strings.Contains(read.Body.String(), `"`+field+`"`) {
			t.Fatal("source read leaked placement details", field)
		}
	}
	requireStatus(t, request(plain, "POST", "/work/result", resultBody, capability), 409)
	requireStatus(t, request(agent, "POST", "/work/result", `{"work_key":"independent-own-review","parent_task_id":"foreign"}`, capability), 400)
	decision := plane.WorkResultDecision{Request: "cannot-accept-proposal", Key: input.Key, Digest: strings.Repeat("f", 64), Decision: "accept", Evidence: "An unexecuted proposal must not become a result."}
	requireStatus(t, request(agent, "POST", "/work/decision", directoryJSON(decision), capability), 409)
	if err = os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	changed := input
	changed.Scope = "Different intent under the same key"
	requireStatus(t, request(agent, "POST", "/work/request", directoryJSON(changed), capability), 409)
	for _, field := range []string{"parent_task_id", "native_session_id", "owner", "session_id", "worker", "context_sha256", "execution_host"} {
		var forged map[string]any
		json.Unmarshal([]byte(body), &forged)
		forged[field] = "foreign"
		requireStatus(t, request(agent, "POST", "/work/request", directoryJSON(forged), capability), 400)
	}
	requireStatus(t, request(agent, "POST", "/work/request?parent=foreign", body, capability), 400)
	requireStatus(t, request(agent, "POST", "/work/request", body, admin), 401)
	requireStatus(t, request(agent, "POST", "/work/request", body, ""), 401)
	for _, method := range f.methods() {
		switch method {
		case "initialize", "initialized", "thread/list", "thread/read", "thread/goal/get", "thread/turns/list", "thread/backgroundTerminals/list":
		default:
			t.Fatal("work request caused native effect", method)
		}
	}
	if p.inputs.Load() != 0 || len(f.s.sessions.List("owner")) != 1 {
		t.Fatal("request started or typed into a worker")
	}
	requireStatus(t, request(f.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	requireStatus(t, request(agent, "POST", "/work/request", body, capability), 409)
	current, err := f.s.sessions.Get("owner", original.ID)
	if err != nil || current.CreatedAt != original.CreatedAt || current.State != "connected" {
		t.Fatal("request changed original lifecycle", current, err)
	}
}
