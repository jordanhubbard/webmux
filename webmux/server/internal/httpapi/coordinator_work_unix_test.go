//go:build unix

package httpapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func nativeWorkRequest() map[string]any {
	return map[string]any{"session_id": "codex:public-one", "work_key": "independent-component-review", "scope": "Review the specified component and report evidence; preserve original required validation.", "needs": plane.WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1000, MemoryBytes: 1 << 30}}
}

func TestOwnerWorkIntakeDerivesNativeParentAndSourceWithoutDispatch(t *testing.T) {
	f := nativePermitFixture(t)
	admin := token(t, f.s, "owner")
	originalPanes := len(f.s.sessions.List("owner"))
	body := directoryJSON(nativeWorkRequest())
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/assignments", body, ""), 401)
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/assignments", body, f.key), 401)
	response := request(f.handler, "POST", "/api/coordinator/assignments", body, admin)
	requireStatus(t, response, 200)
	var a plane.WorkAssignment
	if err := json.Unmarshal(response.Body.Bytes(), &a); err != nil || a.State != "proposed" || a.Worker != nil || a.Spec.ContextDigest == "" || !strings.Contains(a.ParentScope, "PRIVATE_NATIVE_ORIGINAL_SCOPE") {
		t.Fatal(a, err)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("proposal cacheable")
	}
	repeated := request(f.handler, "POST", "/api/coordinator/assignments", body, admin)
	requireStatus(t, repeated, 200)
	var again plane.WorkAssignment
	if err := json.Unmarshal(repeated.Body.Bytes(), &again); err != nil || !reflect.DeepEqual(a, again) {
		t.Fatal(again, err)
	}
	changed := nativeWorkRequest()
	changed["scope"] = "Different work under the same key"
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/assignments", directoryJSON(changed), admin), 409)
	inventory := request(f.handler, "GET", "/api/coordinator/assignments?limit=1", "", admin)
	requireStatus(t, inventory, 200)
	var view plane.WorkInventory
	if err := json.Unmarshal(inventory.Body.Bytes(), &view); err != nil || len(view.Assignments) != 1 || view.Assignments[0].ID != a.ID || view.HistoryEpoch == "" {
		t.Fatal(view, err)
	}
	other := token(t, f.s, "other")
	foreign := request(f.handler, "GET", "/api/coordinator/assignments", "", other)
	requireStatus(t, foreign, 200)
	if strings.Contains(foreign.Body.String(), a.ID) || strings.Contains(foreign.Body.String(), a.ParentScope) {
		t.Fatal("foreign work leaked")
	}
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/assignments", body, other), 409)
	for _, field := range []string{"context_sha256", "parent_task_id", "worker", "execution_host", "native_task_id"} {
		forged := nativeWorkRequest()
		forged[field] = "forged"
		requireStatus(t, request(f.handler, "POST", "/api/coordinator/assignments", directoryJSON(forged), admin), 400)
	}
	requireStatus(t, request(f.handler, "GET", "/api/coordinator/assignments?limit=101", "", admin), 400)
	requireStatus(t, request(f.handler, "GET", "/api/coordinator/assignments?path=/etc/passwd", "", admin), 400)
	for _, method := range f.methods() {
		switch method {
		case "initialize", "initialized", "thread/read", "thread/goal/get", "thread/turns/list":
		default:
			t.Fatal("proposal caused native effect", method)
		}
	}
	if len(f.s.sessions.List("owner")) != originalPanes {
		t.Fatal("proposal created worker pane")
	}
	requireStatus(t, request(f.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/assignments", body, admin), 409)
	requireStatus(t, request(f.handler, "GET", "/api/coordinator/assignments", "", admin), 409)
}

func TestOwnerWorkIntakeRefusesUnreadyInputsAndMissingAuthority(t *testing.T) {
	for _, reason := range []string{"no-authority", "dirty-source", "private-native"} {
		t.Run(reason, func(t *testing.T) {
			f := nativeTaskSubjectFixture(t, reason != "no-authority")
			body := nativeWorkRequest()
			if reason == "dirty-source" {
				if err := os.WriteFile(filepath.Join(f.taskCwd.Load().(string), "uncommitted.txt"), []byte("unready"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if reason == "private-native" {
				body["session_id"] = "codex:native-private"
			}
			requireStatus(t, request(f.handler, "POST", "/api/coordinator/assignments", directoryJSON(body), token(t, f.s, "owner")), 409)
			node, _ := f.s.coordinationNode()
			view, err := f.s.sessionCoord.service.WorkInventory(node, "owner", "", "", 100)
			if err != nil || len(view.Assignments) != 0 {
				t.Fatal("refusal retained executable work", view, err)
			}
		})
	}
}
