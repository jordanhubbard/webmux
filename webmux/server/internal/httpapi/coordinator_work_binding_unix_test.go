//go:build darwin || linux

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

func TestSignedWorkerBindingConnectsScopedIntakeAndAvailabilityToNativeOwner(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(fmt.Sprintf("shared-template=%v", shared), func(t *testing.T) { testSignedWorkerBinding(t, shared) })
	}
}

func testSignedWorkerBinding(t *testing.T, shared bool) {
	f := newNativeCodexHTTPFixture(t)
	sourceServer, _, process, original, _ := taskAdoptionFixture(t)
	if err := f.s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	f.s.sessions = sourceServer.sessions
	f.taskCwd.Store(process.repo)
	f.profile.AllowMessages = true
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	nativeID, invocation := "cadc08a9-0d73-4b44-af10-084a60b44f5b", strings.Repeat("a", 32)
	file, pub, cleanup, err := workerbinding.New(invocation)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	var reads, bindings atomic.Int32
	var scenario atomic.Value
	scenario.Store("valid")
	process.workSourceHook = func(frame recovery.WorkSourceSnapshot) recovery.WorkSourceSnapshot {
		n := reads.Add(1)
		frame.Nonce = fmt.Sprintf("%032x", n)
		frame.Version = "codex-cli 0.174.0"
		frame.MCPPublicKey = pub
		if shared {
			frame.MCPServer = workerbinding.SharedServer
		}
		if scenario.Load().(string) == "forged-server" {
			frame.MCPServer = "owner-chosen-server"
		}
		frame.NativeEvidence = "launch-selector"
		if scenario.Load().(string) == "source-changed" && n == 2 {
			frame.Directory += "-replacement"
		}
		return frame
	}
	node, _ := f.s.coordinationNode()
	ref := coordinationRef(node, original)
	expectedServer := coordinationclient.NativeMCPServerName(ref, invocation)
	if shared {
		expectedServer = workerbinding.SharedServer
	}
	f.workerBindingHook.Store(func(params map[string]any) (any, error) {
		bindings.Add(1)
		args, _ := params["arguments"].(map[string]any)
		nonce, _ := args["nonce"].(string)
		if len(params) != 4 || params["tool"] != workerbinding.Tool || params["threadId"] != nativeID || params["server"] != expectedServer || len(args) != 1 {
			return nil, errors.New("wrong registration")
		}
		proof, e := workerbinding.Sign(file, invocation, nonce, nativeID, workerbinding.CodexVersion)
		switch scenario.Load().(string) {
		case "goal-changed":
			f.taskGoalCreation.Store(200)
		case "privacy-changed":
			f.writeProducer(t, []string{"native-legacy", nativeID})
		case "forged-proof":
			proof.Signature = strings.Repeat("0", 128)
		}
		return proof, e
	})
	admin := token(t, f.s, "owner")
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/task-authorities", directoryJSON(map[string]any{"session_id": "codex:" + nativeID, "authority_server_id": "local"}), admin), 200)
	agent := f.s.CoordinationAgentHandler()
	listener := httptest.NewServer(agent)
	defer listener.Close()
	f.s.EnableSessionCoordination(listener.URL)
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
	call := func(path, body, candidate, instance string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+capability)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(coordinationclient.WorkerInstanceHeader, instance)
		if candidate != "" {
			req.Header.Set(coordinationclient.NativeCandidateHeader, candidate)
		}
		out := httptest.NewRecorder()
		agent.ServeHTTP(out, req)
		return out
	}
	response := call("/availability", `{"available":true}`, nativeID, invocation)
	requireStatus(t, response, 200)
	var offer plane.WorkOffer
	if err = json.Unmarshal(response.Body.Bytes(), &offer); err != nil || !offer.NativeQualified || offer.Native == nil || offer.Native.Session != nativeID || offer.Revision != 1 || reads.Load() != 2 || bindings.Load() != 1 {
		t.Fatal("native bound offer not retained", offer, err)
	}
	// Server-owned admission/delivery uses the retained native target, with no
	// incoming model metadata and no scan of unrelated native conversations.
	proof, source, err := f.s.workSourceProof(context.Background(), "owner", ref, invocation, offer.Native.Session)
	if err != nil || proof.Invocation != invocation || proof.Native.Session != nativeID || source.task.ID != "goal:100" {
		t.Fatal("retained native identity could not be revalidated", proof, err)
	}
	input := plane.WorkRequest{Key: "signed-original-parent-request", Scope: "Review one bounded independent case; preserve all required validation.", Needs: plane.WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1000, MemoryBytes: 1 << 30}}
	response = call("/work/request", directoryJSON(input), nativeID, invocation)
	requireStatus(t, response, 200)
	var receipt plane.WorkRequestReceipt
	if json.Unmarshal(response.Body.Bytes(), &receipt) != nil || coordinationclient.WorkRequestReceiptError(input, receipt) != nil {
		t.Fatal("scoped native request receipt invalid")
	}
	inventory, err := f.s.sessionCoord.service.WorkInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Assignments) != 1 || inventory.Assignments[0].ParentNativeSession != nativeID {
		t.Fatal(inventory, err)
	}
	for _, reason := range []string{"missing-candidate", "invalid-candidate", "unregistered-thread", "wrong-invocation", "forged-server", "forged-proof", "goal-changed", "privacy-changed", "source-changed"} {
		scenario.Store(reason)
		reads.Store(0)
		f.taskGoalCreation.Store(100)
		f.writeProducer(t, []string{"native-legacy"})
		candidate, instance := nativeID, invocation
		switch reason {
		case "missing-candidate":
			candidate = ""
		case "invalid-candidate":
			candidate = "not-a-thread"
		case "unregistered-thread":
			candidate = "01a24ecc-be05-74c1-b931-c1acf3f3de6e"
		case "wrong-invocation":
			instance = strings.Repeat("b", 32)
		}
		response = call("/availability", `{"available":true}`, candidate, instance)
		if response.Code < 400 {
			t.Fatal("unverified native binding admitted", reason, response.Body.String())
		}
	}
	scenario.Store("valid")
	f.taskGoalCreation.Store(100)
	f.writeProducer(t, []string{"native-legacy"})
	local := request(agent, "GET", "/work", "", capability)
	requireStatus(t, local, 200)
	var view plane.WorkerView
	if json.Unmarshal(local.Body.Bytes(), &view) != nil || view.AssignmentOffer == nil || view.AssignmentOffer.Revision != 1 {
		t.Fatal("refusal changed admitted offer", view)
	}
	for _, method := range f.methods() {
		switch method {
		case "initialize", "initialized", "thread/list", "thread/read", "thread/goal/get", "thread/turns/list", "thread/backgroundTerminals/list", "mcpServer/tool/call":
		default:
			t.Fatal("binding caused native execution", method)
		}
	}
	if process.inputs.Load() != 0 || len(f.s.sessions.List("owner")) != 1 {
		t.Fatal("binding changed original worker lifecycle")
	}
	before := bindings.Load()
	requireStatus(t, request(f.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	requireStatus(t, call("/availability", `{"available":true}`, nativeID, invocation), 409)
	if bindings.Load() != before {
		t.Fatal("Terminal mode probed native binding")
	}
}
