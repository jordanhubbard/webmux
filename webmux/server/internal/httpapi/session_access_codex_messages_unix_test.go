//go:build unix

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func enableNativeCodexMessages(t *testing.T, f *nativeCodexHTTPFixture, initialize bool) {
	t.Helper()
	f.profile.AllowMessages = true
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	d, _ := f.s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message")
	federationConfig(t, f.s, d)
	if initialize {
		if _, err := f.s.store.InitializeOriginalOperations(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}
func nativeCodexMessage(t *testing.T, f *nativeCodexHTTPFixture, id, text string) protocol.MessageOperation {
	t.Helper()
	rows, _ := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	if len(rows) != 1 || !containsCapability(rows[0].Capabilities, "session.message") {
		t.Fatal("explicit native message capability missing")
	}
	return protocol.MessageOperation{RequestID: id, Selection: rows[0].Selection, Message: text}
}
func postNativeCodexMessage(f *nativeCodexHTTPFixture, op protocol.MessageOperation) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(op)
	return request(f.handler, "POST", "/session-access/v1/runtimes/codex/sessions/"+op.Selection.SessionID+"/messages", string(raw), f.key)
}
func nativeCodexReceipt(t *testing.T, response *httptest.ResponseRecorder, status int, disposition string) map[string]any {
	t.Helper()
	requireStatus(t, response, status)
	var body struct {
		Receipt map[string]any `json:"receipt"`
	}
	if json.Unmarshal(response.Body.Bytes(), &body) != nil || body.Receipt["disposition"] != disposition {
		t.Fatal("invalid original receipt", response.Body.String())
	}
	return body.Receipt
}
func nativeQueueAdds(f *nativeCodexHTTPFixture) int {
	n := 0
	for _, m := range f.methods() {
		if m == "thread/queue/add" {
			n++
		}
	}
	return n
}

func TestCommonCodexMessageRemainsAvailableAtTerminalCapacity(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, f, true)
	op := nativeCodexMessage(t, f, "control-with-open-terminals", "Preserve the original task and required validation.")
	d, _ := f.s.serverDirectory()
	for i := 0; i < 4; i++ {
		release, ok := f.s.reserveNativeTerminalStream(d.Grants[0].ID)
		if !ok {
			t.Fatal("terminal capacity unavailable before its limit")
		}
		defer release()
	}
	nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	if nativeQueueAdds(f) != 1 {
		t.Fatal("native input was not dispatched exactly once")
	}
}

func TestCommonCodexUnloadedMessageResumesOnceWithoutReplayingOriginal(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, f, true)
	f.statusType.Store("notLoaded")
	op := nativeCodexMessage(t, f, "unloaded-original", "A new exact native instruction")
	for _, method := range f.methods() {
		if method == "thread/resume" {
			t.Fatal("catalog discovery resumed native work")
		}
	}
	first := nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	observation, ok := first["native_observation"].(map[string]any)
	if !ok || observation["startOutcome"] != "acknowledged" || observation["startedTurnId"] != "fixture-native-start" {
		t.Fatal("native start ACK was not kept separate from admission", first)
	}
	if !f.humanReviews.Load() {
		t.Fatal("owner message integration did not declare one-time native human reviews")
	}
	// Re-observation of this original must be a receipt read, even if the
	// native session has subsequently unloaded. It is not a second wake/send.
	f.statusType.Store("notLoaded")
	nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	nativeCodexReceipt(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/operations/"+op.RequestID, "", f.key), 200, "admitted")
	resumes, starts := 0, 0
	for _, method := range f.methods() {
		if method == "thread/queue/start" {
			starts++
		}
		if method == "thread/resume" {
			resumes++
		}
	}
	if resumes != 1 || starts != 1 || nativeQueueAdds(f) != 1 {
		t.Fatal("original was resumed/replayed", resumes, nativeQueueAdds(f))
	}
}
func TestCommonCodexMessagesDurablyAdmitOnceAndReturnOnlyOriginalProvenance(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, f, true)
	op := nativeCodexMessage(t, f, "original-message", "PRIVATE fixture text")
	first := postNativeCodexMessage(f, op)
	receipt := nativeCodexReceipt(t, first, 202, "admitted")
	if receipt["replayed"] != false || receipt["request_id"] != op.RequestID {
		t.Fatal("initial admission provenance wrong")
	}
	second := postNativeCodexMessage(f, op)
	replayed := nativeCodexReceipt(t, second, 202, "admitted")
	if replayed["replayed"] != true || replayed["id"] != receipt["id"] || nativeQueueAdds(f) != 1 {
		t.Fatal("duplicate native message dispatched")
	}
	changed := op
	changed.Message = "different"
	requireStatus(t, postNativeCodexMessage(f, changed), 409)
	current := request(f.handler, "GET", "/session-access/v1/runtimes/codex/operations/"+op.RequestID, "", f.key)
	nativeCodexReceipt(t, current, 200, "admitted")
	for _, r := range []*httptest.ResponseRecorder{first, second, current} {
		if strings.Contains(r.Body.String(), op.Message) || strings.Contains(r.Body.String(), f.key) {
			t.Fatal("receipt exposed private input or credential")
		}
	}
	raw, err := os.ReadFile(f.s.store.Home + "/data/original-operations.yaml")
	if err != nil || strings.Contains(string(raw), op.Message) {
		t.Fatal("original journal retained message plaintext", err)
	}
}
func TestCommonCodexNativeResponseLossRecoversPositivePendingEvidenceWithoutResend(t *testing.T) {
	for _, pending := range []bool{true, false} {
		t.Run(map[bool]string{true: "pending", false: "not-observed"}[pending], func(t *testing.T) {
			f := newNativeCodexHTTPFixture(t)
			enableNativeCodexMessages(t, f, true)
			op := nativeCodexMessage(t, f, "uncertain-native-message", "fixture")
			f.loseQueueReply.Store(true)
			nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "uncertain")
			nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "uncertain")
			if !pending {
				f.queuedMu.Lock()
				f.queued = nil
				f.queuedMu.Unlock()
			}
			response := request(f.handler, "GET", "/session-access/v1/runtimes/codex/operations/"+op.RequestID, "", f.key)
			disposition := "uncertain"
			if pending {
				disposition = "admitted"
			}
			nativeCodexReceipt(t, response, 200, disposition)
			if nativeQueueAdds(f) != 1 {
				t.Fatal("uncertain native queue was replayed")
			}
		})
	}
}
func TestCommonCodexMessagesRequireExplicitControlFlagScopeJournalAndFreshSelection(t *testing.T) {
	for _, kind := range []string{"disabled", "no-scope", "no-journal", "stale", "private"} {
		t.Run(kind, func(t *testing.T) {
			f := newNativeCodexHTTPFixture(t)
			enableNativeCodexMessages(t, f, kind != "no-journal")
			op := nativeCodexMessage(t, f, "denied-message", "fixture")
			expected := 0
			switch kind {
			case "disabled":
				f.profile.AllowMessages = false
				f.s.store.WriteConfig("codex-runtime.yaml", f.profile)
				expected = 501
			case "no-scope":
				d, _ := f.s.serverDirectory()
				d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
				federationConfig(t, f.s, d)
				expected = 403
			case "no-journal":
				expected = 503
			case "stale":
				op.Selection.ExpiresAtMS = time.Now().Add(-time.Second).UnixMilli()
				expected = 409
			case "private":
				op.Selection.SessionID = "native-private"
				expected = 409
			}
			requireStatus(t, postNativeCodexMessage(f, op), expected)
			if nativeQueueAdds(f) != 0 {
				t.Fatal("unsupported/private/stale/unreserved message reached native queue")
			}
		})
	}
}
func TestCommonCodexOriginalReceiptSurvivesCredentialRenewalNativeLossAndProcessSecretChange(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, f, true)
	op := nativeCodexMessage(t, f, "durable-original", "fixture")
	first := nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	d, _ := f.s.serverDirectory()
	d.Grants[0].Credential = strings.Repeat("renewed-codex-message-", 3)
	federationConfig(t, f.s, d)
	f.key = d.Grants[0].Credential
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := New(f.s.store, Options{Name: "replacement", JWTSecret: strings.Repeat("replacement-fixture-secret-", 2)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { next.Close() })
	f.s = next
	f.handler = next.Handler()
	if err := os.Remove(f.producer); err != nil {
		t.Fatal(err)
	}
	response := request(f.handler, "GET", "/session-access/v1/runtimes/codex/operations/"+op.RequestID, "", f.key)
	current := nativeCodexReceipt(t, response, 200, "admitted")
	if current["id"] != first["id"] || nativeQueueAdds(f) != 1 {
		t.Fatal("historical native original depended on live daemon or old credential")
	}
	nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	if nativeQueueAdds(f) != 1 {
		t.Fatal("original replayed after native loss")
	}
}
func TestCommonCodexAuthorityLossAfterNativeAdmissionReturnsUncertainty(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, f, true)
	op := nativeCodexMessage(t, f, "changed-authority-original", "fixture")
	f.holdQueue.Store(true)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postNativeCodexMessage(f, op) }()
	select {
	case <-f.queueStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("native admission did not start")
	}
	d, _ := f.s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
	federationConfig(t, f.s, d)
	close(f.queueRelease)
	select {
	case response := <-done:
		nativeCodexReceipt(t, response, 202, "uncertain")
	case <-time.After(2 * time.Second):
		t.Fatal("native submission did not settle")
	}
	response := request(f.handler, "GET", "/session-access/v1/runtimes/codex/operations/"+op.RequestID, "", f.key)
	nativeCodexReceipt(t, response, 200, "admitted")
	if nativeQueueAdds(f) != 1 {
		t.Fatal("authority-loss recovery replayed a native message")
	}
}

func TestCommonCodexActualBridgeClientMessageInterop(t *testing.T) {
	node := os.Getenv("OMNI_CODEX_INTEROP_NODE")
	module := os.Getenv("OMNI_CODEX_INTEROP_MODULE")
	expected := os.Getenv("OMNI_CODEX_INTEROP_MODULE_SHA256")
	if node == "" || module == "" || len(expected) != 64 {
		t.Skip("explicit qualified native Node and bridge module not configured")
	}
	raw, err := os.ReadFile(module)
	if err != nil {
		t.Fatal("bridge module unavailable")
	}
	hash := sha256.Sum256(raw)
	if hex.EncodeToString(hash[:]) != expected {
		t.Fatal("bridge module changed")
	}
	target := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, target, true)
	remote := httptest.NewServer(target.handler)
	t.Cleanup(remote.Close)
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	td, _ := target.s.serverDirectory()
	runtime, err := target.s.commonTerminalRuntime("owner", td.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	d, _ := source.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message")
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	d.Servers = []serverPeer{{ID: "remote", Name: "Peer fixture", URL: remote.URL, AllowHTTP: true, Credential: target.key, SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "webmux", "codex")}}
	federationConfig(t, source, d)
	controller := httptest.NewServer(h)
	t.Cleanup(controller.Close)
	payload, _ := json.Marshal(map[string]string{"origin": controller.URL, "key": key, "module": module})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	script := nativeCodexBridgeMessageScript
	command := exec.CommandContext(ctx, node, "--input-type=module", "-e", script)
	command.Stdin = bytes.NewReader(payload)
	output, err := command.Output()
	if err != nil {
		t.Fatalf("actual bridge native message interoperability failed: %v", err)
	}
	if string(output) != `{"ok":true}` || nativeQueueAdds(target) != 1 {
		t.Fatal("bridge fixture did not preserve one original native admission")
	}
}

const nativeCodexBridgeMessageScript = `
 import assert from 'node:assert/strict';import {pathToFileURL} from 'node:url';
 let raw='';for await(const chunk of process.stdin)raw+=chunk;const config=JSON.parse(raw);
 const {WebMuxControllerClient}=await import(pathToFileURL(config.module).href);
 const context={ownerId:'phone',installationBinding:'owned-fixture',authorize(){}};
 const client=new WebMuxControllerClient({origin:config.origin,account:'owner',credential:()=>({ownerId:'phone',account:'owner',generation:'message-native-fixture',token:config.key}),allowLoopbackHTTP:true});
 const peers=await client.listPeers(context),peer=peers.peers.find(p=>p.id==='remote');assert.ok(peer);
 const page=await client.listRuntimeSessions(peer.id,'codex',context,peer.peerSelection);
 assert.equal(page.sessions.length,1);assert.ok(page.sessions[0].capabilities.includes('session.message'));
 const operation={requestId:'bridge-native-message',selection:page.sessions[0].selection,message:'PRIVATE native bridge fixture'};
 const first=await client.messageRuntimeSession(peer.id,'codex',context,peer.peerSelection,operation);
 assert.equal(first.disposition,'admitted');assert.equal(first.executionConfirmed,false);
 const second=await client.messageRuntimeSession(peer.id,'codex',context,peer.peerSelection,operation);
 assert.equal(second.disposition,'admitted');assert.equal(second.id,first.id);assert.equal(second.replayed,true);
 const receipt=await client.readRuntimeReceipt(peer.id,'codex',operation.requestId,context,peer.peerSelection);
 assert.equal(receipt.disposition,'admitted');assert.equal(receipt.id,first.id);
 assert.deepEqual(receipt.selection,operation.selection);
 assert.equal(JSON.stringify([first,second,receipt]).includes(operation.message),false);
 assert.equal(JSON.stringify([first,second,receipt]).includes(config.key),false);
 process.stdout.write('{"ok":true}');
 `

func runNativeCodexBridgeMessageProbe(t *testing.T, handler http.Handler, key string) {
	t.Helper()
	node := os.Getenv("OMNI_CODEX_INTEROP_NODE")
	module := os.Getenv("OMNI_CODEX_INTEROP_MODULE")
	expected := os.Getenv("OMNI_CODEX_INTEROP_MODULE_SHA256")
	if node == "" || module == "" || len(expected) != 64 {
		t.Skip("explicit bridge module/node required")
	}
	raw, err := os.ReadFile(module)
	if err != nil {
		t.Fatal("bridge module unavailable")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != expected {
		t.Fatal("bridge module changed")
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	payload, _ := json.Marshal(map[string]string{"origin": server.URL, "key": key, "module": module})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "--input-type=module", "-e", nativeCodexBridgeMessageScript)
	cmd.Stdin = bytes.NewReader(payload)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("actual bridge/native message probe failed: %v", err)
	}
	if string(output) != `{"ok":true}` {
		t.Fatal("actual bridge/native probe response invalid")
	}
}

func TestCommonCodexOriginalsAreIsolatedByReceivingClientGrant(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, f, true)
	op := nativeCodexMessage(t, f, "caller-scoped-original", "fixture")
	nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	d, _ := f.s.serverDirectory()
	other := d.Grants[0]
	other.ID = "another-caller"
	other.Credential = strings.Repeat("another-native-caller-", 3)
	d.Grants = append(d.Grants, other)
	federationConfig(t, f.s, d)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/operations/"+op.RequestID, "", other.Credential), 404)
	if nativeQueueAdds(f) != 1 {
		t.Fatal("foreign receipt query changed native state")
	}
}
func TestCommonCodexUncertainEvidenceRequiresOriginalInputAndThreadIdentity(t *testing.T) {
	for _, kind := range []string{"wrong-client", "wrong-text", "replaced-thread"} {
		t.Run(kind, func(t *testing.T) {
			f := newNativeCodexHTTPFixture(t)
			enableNativeCodexMessages(t, f, true)
			op := nativeCodexMessage(t, f, "pinned-evidence", "fixture")
			f.loseQueueReply.Store(true)
			nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "uncertain")
			f.queuedMu.Lock()
			switch kind {
			case "wrong-client":
				f.queued[0]["clientUserMessageId"] = "foreign-client"
			case "wrong-text":
				f.queued[0]["input"] = []any{map[string]any{"type": "text", "text": "different"}}
			case "replaced-thread":
				f.createdAt.Store(43)
			}
			f.queuedMu.Unlock()
			nativeCodexReceipt(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/operations/"+op.RequestID, "", f.key), 200, "uncertain")
			if nativeQueueAdds(f) != 1 {
				t.Fatal("unmatched native evidence authorized replay")
			}
		})
	}
}
