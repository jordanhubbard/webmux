//go:build darwin || linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// These tests qualify HTTPS authority, native delivery and replay protection,
// not the CI machine's spare capacity. Resource refusals are covered separately
// in coordination/assignments_test.go; real host collection has hostmetrics tests
// and the two-host native qualification. Never condition protocol success on
// whether concurrent compiler jobs happen to saturate the runner's CPU.
type peerProtocolHardware struct{}

func (peerProtocolHardware) Sample(context.Context, string) hostmetrics.Snapshot {
	now := time.Now().UTC()
	metric := func(v float64) hostmetrics.Metric {
		return hostmetrics.Metric{Value: &v, Source: "peer protocol fixture"}
	}
	return hostmetrics.Snapshot{Contract: hostmetrics.Contract, OS: runtime.GOOS, Arch: runtime.GOARCH, ObservedAt: now, ExpiresAt: now.Add(hostmetrics.MaxAge), CPU: hostmetrics.CPU{Logical: 4, Utilization: metric(0), Load1: metric(0)}, Memory: hostmetrics.Memory{Total: metric(8 << 30), Available: metric(8 << 30), Pressure: metric(0)}, Swap: hostmetrics.Swap{Total: metric(0), Used: metric(0), In: metric(0), Out: metric(0)}, Disk: hostmetrics.Disk{Scope: "webmux-home", Total: metric(100 << 30), Available: metric(100 << 30)}, GPUStatus: "observed", GPUs: []hostmetrics.GPU{}}
}
func (p peerProtocolHardware) Latest() *hostmetrics.Snapshot {
	s := p.Sample(context.Background(), "")
	return &s
}

type peerAdmissionHTTPFixture struct {
	tls                                        *httptest.Server
	exchangeHook                               *atomic.Value
	f                                          *nativeCodexHTTPFixture
	process                                    *taskAdoptionProcess
	original                                   session.Session
	nativeID, invocation, node, source, secret string
	offer                                      plane.WorkOffer
	envelope                                   plane.PeerWorkEnvelope
	reads                                      *atomic.Int64
	revoke                                     *atomic.Bool
	call                                       func(any) (int, []byte)
	callAgent                                  func(string, any) *httptest.ResponseRecorder
}

func newPeerAdmissionHTTPFixture(t *testing.T, sourceNodes ...string) *peerAdmissionHTTPFixture {
	t.Helper()
	f := newNativeCodexHTTPFixture(t)
	f.s.hardware = peerProtocolHardware{}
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
	const nativeID = "cadc08a9-0d73-4b44-af10-084a60b44f5b"
	invocation := strings.Repeat("a", 32)
	file, pub, cleanup, err := workerbinding.New(invocation)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	var reads atomic.Int64
	var revoke atomic.Bool
	process.workSourceHook = func(frame recovery.WorkSourceSnapshot) recovery.WorkSourceSnapshot {
		frame.Nonce = fmt.Sprintf("%032x", reads.Add(1))
		frame.Version = "codex-cli 0.174.0"
		frame.MCPPublicKey = pub
		frame.NativeEvidence = "launch-selector"
		return frame
	}
	f.workerBindingHook.Store(func(params map[string]any) (any, error) {
		args, _ := params["arguments"].(map[string]any)
		nonce, _ := args["nonce"].(string)
		if revoke.CompareAndSwap(true, false) {
			d, err := f.s.serverDirectory()
			if err != nil {
				return nil, err
			}
			for i := range d.Grants {
				if d.Grants[i].ID == "work-source" {
					d.Grants[i].CoordinationWork = false
				}
			}
			if err = f.s.store.WriteConfig("servers.yaml", d); err != nil {
				return nil, err
			}
		}
		return workerbinding.Sign(file, invocation, nonce, nativeID, workerbinding.CodexVersion)
	})
	agent := f.s.CoordinationAgentHandler()
	listener := httptest.NewServer(agent)
	t.Cleanup(listener.Close)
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
	callAgent := func(route string, body any) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", route, strings.NewReader(directoryJSON(body)))
		r.Header.Set("Authorization", "Bearer "+capability)
		r.Header.Set(coordinationclient.WorkerInstanceHeader, invocation)
		r.Header.Set(coordinationclient.NativeCandidateHeader, nativeID)
		w := httptest.NewRecorder()
		agent.ServeHTTP(w, r)
		return w
	}
	available := callAgent("/availability", map[string]any{"available": true, "seconds": 120})
	requireStatus(t, available, 200)
	var offer plane.WorkOffer
	if json.Unmarshal(available.Body.Bytes(), &offer) != nil || !offer.NativeQualified {
		t.Fatal(available.Body.String())
	}
	source := strings.Repeat("b", 32)
	if len(sourceNodes) > 0 {
		source = sourceNodes[0]
	}
	if _, err = f.s.sessionCoord.service.PinTaskAuthority(node, "owner", offer.Project, source); err != nil {
		t.Fatal(err)
	}
	view, err := f.s.sessionCoord.service.WorkInventory(node, "owner", "", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	spec := plane.WorkSpec{Key: "https-peer-unit", Parent: strings.Repeat("c", 64), Scope: "Inspect this independent committed input; preserve original goals and validation.", ContextDigest: offer.ContextDigest, Needs: plane.WorkNeeds{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUMillis: 1, MemoryBytes: 1}}
	hash := sha256.Sum256([]byte("source-owner\n" + offer.Project + "\n" + spec.Parent + "\n" + spec.Key))
	e := plane.PeerWorkEnvelope{Contract: plane.PeerWorkContract, SourceNode: source, SourceOwner: "source-owner", SourceEpoch: strings.Repeat("d", 32), Assignment: hex.EncodeToString(hash[:]), DestinationEpoch: view.HistoryEpoch, Worker: offer.Worker, OfferRevision: offer.Revision, Project: offer.Project, Spec: spec}
	secret := strings.Repeat("peer-admission-fixture-", 3)
	d, err := f.s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	d.Grants = append(d.Grants, serverGrant{ID: "work-source", Owner: "owner", Credential: secret, Coordination: true, CoordinationWork: true, SourceNode: source, SourceOwner: "source-owner"})
	federationConfig(t, f.s, d)
	var exchangeHook atomic.Value
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == coordinationWorkPath {
			if hook := exchangeHook.Load(); hook != nil {
				hook.(func(http.Handler, http.ResponseWriter, *http.Request))(f.handler, w, r)
				return
			}
		}
		f.handler.ServeHTTP(w, r)
	}))
	t.Cleanup(tls.Close)
	call := func(payload any) (int, []byte) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		r, err := http.NewRequest("POST", tls.URL+coordinationWorkPath, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("Content-Type", "application/json")
		response, err := tls.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, body
	}
	return &peerAdmissionHTTPFixture{tls: tls, exchangeHook: &exchangeHook, f: f, process: process, original: original, nativeID: nativeID, invocation: invocation, node: node, source: source, secret: secret, offer: offer, envelope: e, reads: &reads, revoke: &revoke, call: call, callAgent: callAgent}
}

func TestPeerWorkHTTPSAdmissionBindsLiveSignedWorkerAndRetainsCompletion(t *testing.T) {
	p := newPeerAdmissionHTTPFixture(t)
	f, process, original := p.f, p.process, p.original
	nativeID, invocation, node, source, secret := p.nativeID, p.invocation, p.node, p.source, p.secret
	offer, e, reads, revoke, call, callAgent := p.offer, p.envelope, p.reads, p.revoke, p.call, p.callAgent
	var err error
	status, raw := call(peerWorkExchange{Operation: "status", Envelope: e})
	var receipt plane.PeerWorkReceipt
	if status != 200 || json.Unmarshal(raw, &receipt) != nil || receipt.State != "absent" || !receipt.Valid(e) {
		t.Fatal(status, string(raw))
	}
	requireStatus(t, request(f.handler, "POST", coordinationWorkPath, directoryJSON(peerWorkExchange{Operation: "status", Envelope: e}), secret), 403)
	requireStatus(t, request(f.handler, "POST", coordinationWorkPath, directoryJSON(peerWorkExchange{Operation: "status", Envelope: e}), token(t, f.s, "owner")), 401)
	status, _ = call(peerWorkExchange{Operation: "running", Envelope: e})
	if status != 400 {
		t.Fatal("peer received a worker start operation", status)
	}
	status, _ = call(map[string]any{"operation": "admit", "envelope": e, "native_session_id": "forged"})
	if status != 400 {
		t.Fatal("peer supplied native identity", status)
	}
	foreign := e
	foreign.Worker.Owner = "other"
	status, _ = call(peerWorkExchange{Operation: "admit", Envelope: foreign})
	if status != 403 {
		t.Fatal("wrong receiving owner admitted", status)
	}
	f.taskGoalCreation.Store(200)
	status, _ = call(peerWorkExchange{Operation: "admit", Envelope: e})
	if status != 409 {
		t.Fatal("changed worker goal admitted", status)
	}
	f.taskGoalCreation.Store(100)
	revoke.Store(true)
	status, raw = call(peerWorkExchange{Operation: "admit", Envelope: e})
	if status != 401 {
		t.Fatal("grant withdrawn during native probing still admitted work", status, string(raw))
	}
	unadmitted, err := f.s.sessionCoord.service.WorkInventory(node, "owner", "", "", 100)
	if err != nil || len(unadmitted.Assignments) != 0 {
		t.Fatal("revoked admission reserved resources", unadmitted, err)
	}
	requireStatus(t, request(f.handler, "PUT", "/api/server-grants/work-source", `{"owner":"owner","coordination_work":true}`, token(t, f.s, "owner")), 204)
	status, raw = call(peerWorkExchange{Operation: "admit", Envelope: e})
	if status != 200 || json.Unmarshal(raw, &receipt) != nil || receipt.State != "admitted" || !receipt.Valid(e) {
		t.Fatal(status, string(raw))
	}
	before := reads.Load()
	status, raw = call(peerWorkExchange{Operation: "admit", Envelope: e})
	if status != 200 || reads.Load() != before {
		t.Fatal("retry probed worker or repeated admission", status, string(raw))
	}
	for _, action := range []string{"acknowledge", "running", "result"} {
		r := plane.WorkReport{Request: "https-worker-" + action, Assignment: e.DestinationID(), Fence: receipt.Fence, Action: action}
		if action == "result" {
			r.Text = "Untrusted test result; source validation remains required."
		}
		requireStatus(t, callAgent("/assignments/report", r), 200)
	}
	f.taskGoalStatus.Store("complete")
	f.taskTurnStatus.Store("completed")
	f.statusType.Store("idle")
	f.s.maintainWorkCompletion(context.Background())
	status, raw = call(peerWorkExchange{Operation: "status", Envelope: e})
	if status != 200 || json.Unmarshal(raw, &receipt) != nil || receipt.State != "completed" || !receipt.Valid(e) || receipt.ExecutionAdmission {
		t.Fatal(status, string(raw))
	}
	for _, private := range []string{nativeID, process.repo, invocation, "wmc1."} {
		if strings.Contains(string(raw), private) {
			t.Fatal("receipt leaked private worker context", private)
		}
	}
	tasks, err := f.s.sessionCoord.service.TaskInventory(node, "owner", offer.Project, "", 100)
	if err != nil || len(tasks.Tasks) != 0 || len(tasks.Authorities) != 1 || tasks.Authorities[0].Node != source {
		t.Fatal("remote admission changed task authority", tasks, err)
	}
	if process.inputs.Load() != 0 || len(f.s.sessions.List("owner")) != 1 {
		t.Fatal("admission typed into or replaced worker")
	}
	for _, method := range f.methods() {
		if method == "turn/steer" || method == "turn/start" || method == "thread/goal/set" {
			t.Fatal("admission caused native input", method)
		}
	}
	// Summary permission without the dedicated work grant cannot fetch history.
	requireStatus(t, request(f.handler, "PUT", "/api/server-grants/work-source", `{"owner":"owner","coordination_work":false}`, token(t, f.s, "owner")), 204)
	status, _ = call(peerWorkExchange{Operation: "status", Envelope: e})
	if status != 403 {
		t.Fatal("revoked work grant retained access", status)
	}
	current, err := f.s.sessions.Get("owner", original.ID)
	if err != nil || current.CreatedAt != original.CreatedAt || current.State != "connected" {
		t.Fatal("admission replaced original process", current, err)
	}
}
