package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func TestCommonHTTPNativeMACFixture(t *testing.T) {
	path := os.Getenv("OMNI_NATIVE_MAC_FIXTURE_FILE")
	if path == "" {
		t.Skip("requires an explicitly owned native MAC HTTP/PostgreSQL fixture")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		t.Fatal("owned native fixture metadata unavailable")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("owned native fixture metadata unreadable")
	}
	var input struct {
		NodeBinary   string `json:"node_binary"`
		NodeSHA256   string `json:"node_sha256"`
		ClientModule string `json:"client_module"`
		Owned        bool   `json:"owned_fixture"`
		URL          string `json:"url"`
		Token        string `json:"token"`
		Authority    string `json:"authority_id"`
		Host         string `json:"host_id"`
		Human        string `json:"human_id"`
		OwnAgent     string `json:"own_agent_id"`
		ForeignAgent string `json:"foreign_agent_id"`
	}
	if json.Unmarshal(raw, &input) != nil || !input.Owned || !validRuntimeOrigin(input.URL, true) || !strings.HasPrefix(input.URL, "http://127.0.0.1:") {
		t.Fatal("invalid owned native fixture")
	}
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := commonTerminalGrant(t, s)
	directory, _ := s.serverDirectory()
	directory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "terminal.observe", "terminal.input")
	directory.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "mac")
	federationConfig(t, s, directory)
	principal := protocol.Principal{AuthorityID: input.Authority, SubjectID: input.Human}
	profile := sessionRuntimeProfile{RuntimeID: "mac", WebMuxOwner: "owner", URL: input.URL, AllowHTTP: true, Credential: input.Token,
		AuthorityID: input.Authority, HostID: input.Host, NativeOwner: principal, NativePrincipal: principal}
	if err = s.store.WriteConfig("session-access.yaml", sessionRuntimeProfiles{Version: 1, Providers: []sessionRuntimeProfile{profile}}); err != nil {
		t.Fatal(err)
	}
	root := request(h, "GET", "/session-access/v1", "", key)
	requireStatus(t, root, http.StatusOK)
	if strings.Contains(root.Body.String(), input.Token) {
		t.Fatal("native fixture credential leaked")
	}
	listing := request(h, "GET", "/session-access/v1/runtimes/mac/sessions", "", key)
	requireStatus(t, listing, http.StatusOK)
	var inventory struct {
		Sessions []commonSession `json:"sessions"`
	}
	if json.Unmarshal(listing.Body.Bytes(), &inventory) != nil {
		t.Fatal("native inventory unavailable")
	}
	found := false
	for _, row := range inventory.Sessions {
		if row.ID == input.ForeignAgent {
			t.Fatal("foreign native owner exposed")
		}
		if row.ID == input.OwnAgent {
			found = true
		}
		if row.Reachability != "unknown" {
			t.Fatal("native catalog became a reachability claim")
		}
	}
	if !found {
		t.Fatal("own native agent absent")
	}
	// A separate controller reads and messages this native catalog through one
	// enrolled WebMux hop without acquiring the native MAC credential.
	receiver := httptest.NewServer(h)
	defer receiver.Close()
	controller, controllerHandler := fixture(t, "local")
	federationAccounts(t, controller)
	controllerKey := commonTerminalGrant(t, controller)
	controllerDirectory, _ := controller.serverDirectory()
	controllerDirectory.Grants[0].Credential = strings.Repeat("native-peer-controller-fixture-", 3)
	controllerKey = controllerDirectory.Grants[0].Credential
	controllerDirectory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "terminal.observe", "terminal.input")
	controllerDirectory.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "mac")
	receiverRuntime, err := s.commonTerminalRuntime("owner", directory.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	controllerDirectory.Servers = []serverPeer{{ID: "receiver", Name: "Owned native receiver", URL: receiver.URL, AllowHTTP: true,
		Credential: key, SessionOwner: "owner", SessionPrincipal: receiverRuntime.Owner, SessionRuntimes: fixtureSessionSet(t, "webmux", "mac")}}
	federationConfig(t, controller, controllerDirectory)
	peerRevision := peerSelection(t, controllerHandler, controllerKey, "receiver")
	peerRows := commonPeerReadRequest(controllerHandler, controllerKey, "/session-access/v1/peers/receiver/runtimes/mac/sessions", peerRevision)
	requireStatus(t, peerRows, 200)
	if strings.Contains(peerRows.Body.String(), input.ForeignAgent) || strings.Contains(peerRows.Body.String(), input.Token) {
		t.Fatal("native peer routing exposed a foreign agent or native credential")
	}
	var peerInventory struct{ Sessions []commonSession }
	if json.Unmarshal(peerRows.Body.Bytes(), &peerInventory) != nil {
		t.Fatal("native peer inventory unavailable")
	}
	peerOwn := false
	for _, row := range peerInventory.Sessions {
		if row.ID == input.OwnAgent {
			peerOwn = true
		}
	}
	if !peerOwn {
		t.Fatal("native peer routing omitted the owned session")
	}
	ownPath := "/session-access/v1/runtimes/mac/sessions/" + input.OwnAgent
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/mac/sessions/"+input.ForeignAgent, "", key), 404)
	status := request(h, "GET", ownPath, "", key)
	requireStatus(t, status, 200)
	var observed struct {
		Session commonSession `json:"session"`
	}
	if json.Unmarshal(status.Body.Bytes(), &observed) != nil || observed.Session.Selection.Validate() != nil {
		t.Fatal("native selection unavailable")
	}
	op := protocol.MessageOperation{RequestID: "native-owned-message-1", Selection: observed.Session.Selection, Message: "one owned native fixture message"}
	encoded, _ := json.Marshal(op)
	peerPath := "/session-access/v1/peers/receiver/runtimes/mac"
	for i := 0; i < 2; i++ {
		requireStatus(t, peerOperationRequest(controllerHandler, controllerKey, "POST", peerPath+"/sessions/"+input.OwnAgent+"/messages", peerRevision, string(encoded)), 202)
	}
	receipt := peerOperationRequest(controllerHandler, controllerKey, "GET", peerPath+"/operations/"+op.RequestID, peerRevision, "")
	requireStatus(t, receipt, 200)
	var original struct {
		Receipt struct {
			RequestID   string `json:"request_id"`
			Disposition string `json:"disposition"`
			ID          string `json:"id"`
		} `json:"receipt"`
	}
	if json.Unmarshal(receipt.Body.Bytes(), &original) != nil || original.Receipt.RequestID != op.RequestID || original.Receipt.Disposition != "admitted" || original.Receipt.ID == "" {
		t.Fatal("original durable native receipt not observed")
	}

	if input.ClientModule != "" || input.NodeBinary != "" {
		binary, err := os.ReadFile(input.NodeBinary)
		sum := sha256.Sum256(binary)
		if err != nil || hex.EncodeToString(sum[:]) != input.NodeSHA256 || !filepath.IsAbs(input.NodeBinary) || !filepath.IsAbs(input.ClientModule) {
			t.Fatal("pinned owned bridge client fixture unavailable")
		}

		var newOperationPosts atomic.Int32
		bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/messages") {
				raw, err := io.ReadAll(io.LimitReader(r.Body, protocol.MaxMessageOperationBytes+1))
				r.Body = io.NopCloser(bytes.NewReader(raw))
				operation, decodeErr := protocol.DecodeMessageOperation(raw)
				if err == nil && decodeErr == nil && operation.RequestID != op.RequestID {
					newOperationPosts.Add(1)
					response := httptest.NewRecorder()
					controllerHandler.ServeHTTP(response, r)
					if response.Code != 202 {
						t.Error("owned voice message was not admitted")
						writeError(w, 502, "fixture")
						return
					}
					// Lose the controller reply only after real native admission.
					connection, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						_ = connection.Close()
					}
					return
				}
			}
			controllerHandler.ServeHTTP(w, r)
		}))
		defer bridge.Close()
		terminalID := nativeSessionFixture(t, s, 1)[0]
		state := t.TempDir()
		script := `import {pathToFileURL} from 'node:url';
let raw='';for await(const part of process.stdin)raw+=part;
const config=JSON.parse(raw);
try{
 const {WebMuxControllerClient,WebMuxPortal,WebMuxVoiceRequests}=await import(pathToFileURL(config.module).href);
 const context={ownerId:'owned-phone-fixture',authorize(){}},binding='a'.repeat(64);
 const client=new WebMuxControllerClient({origin:config.origin,account:'owner',allowLoopbackHTTP:true,
  credential:()=>({ownerId:context.ownerId,account:'owner',generation:'owned-fixture',token:config.token})});
 const {peers}=await client.listPeers(context),peer=peers.find(v=>v.id==='receiver');
 if(!peer?.enrolled||!peer.credentialReady)throw Error('owned_peer_unavailable');
 const page=await client.listRuntimeSessions(peer.id,'mac',context,peer.peerSelection);
 if(!page.sessions.some(v=>v.id===config.own)||page.sessions.some(v=>v.id===config.foreign))throw Error('native_owner_mismatch');
 if(!config.recover){
  const receipt=await client.messageRuntimeSession(peer.id,'mac',context,peer.peerSelection,{
   requestId:config.operation.request_id,selection:config.operation.selection,message:config.operation.message});
  if(receipt.disposition!=='admitted')throw Error('native_admission_unavailable');
 }
 const original=await client.readRuntimeReceipt(peer.id,'mac',config.operation.request_id,context,peer.peerSelection);
 if(original.disposition!=='admitted'||original.requestId!==config.operation.request_id)throw Error('native_receipt_unavailable');
 const portal=new WebMuxPortal({state:config.state,readConfiguration:()=>({
  version:1,enabled:true,origin:config.origin,account:'owner',ownerId:context.ownerId,
  installationBinding:binding,allowLoopbackHTTP:true,generation:'native-fixture',
  runtimeAccess:{contract:'cooperating-sessions/v1',token:config.token}})});
 const broker=new WebMuxVoiceRequests({portal});
 const scope={deviceId:context.ownerId,callId:config.recover?'recovered-call':'fixture-call',threadId:'fixture-thread',installationBinding:binding,instanceId:'fixture-boot'};
 const foreground={...context,installationBinding:binding,leaseAuthorize(){}};
 async function voice(input){
  const pending=broker.request(scope,input,{authorize(){},liveAuthorize(){},inputEpoch:1});
  const proposal=broker.poll(scope,context.authorize).request,write=input.action==='runtimeMessage';
  if(proposal.confirmationRequired!==write)throw Error('confirmation_boundary_mismatch');
  if(write&&(proposal.display.title!=='Send native session message'||proposal.display.sessionID!==config.own||
   proposal.display.authorityID!==page.runtime.authorityId||proposal.display.hostID!==page.runtime.hostId||proposal.display.input!==input.message))throw Error('exact_confirmation_target_mismatch');
  await broker.execute(scope,{requestId:proposal.requestId,confirmed:write},foreground);
  return pending;
 }
 try{
  const peers=await voice({action:'peers'}),chosen=peers.peers.find(v=>v.id==='receiver');
  const base={portalId:peers.portalId,peerId:chosen.id,peerSelection:chosen.peerSelection};
  await voice({action:'runtimes',...base});
  const agents=await voice({action:'runtimeSessions',...base,runtimeId:'mac'});
  if(!agents.sessions.some(v=>v.id===config.own)||agents.sessions.some(v=>v.id===config.foreign))throw Error('voice_owner_mismatch');
  await voice({action:'runtimeStatus',...base,runtimeId:'mac',sessionId:config.own});
  if(config.recover){
   const retained=await voice({action:'runtimeOperations'}),pending=retained.operations.filter(v=>v.disposition==='uncertain');
   if(pending.length!==1||!portal.unresolvedExternalOperation({deviceId:context.ownerId,installation:binding,threadId:scope.threadId}))throw Error('durable_original_unavailable');
   const result=await voice({action:'runtimeReceipt',...base,runtimeId:'mac',requestId:pending[0].requestId});
   if(result.receipt.disposition!=='admitted'||portal.unresolvedExternalOperation({deviceId:context.ownerId,installation:binding,threadId:scope.threadId}))throw Error('original_reconciliation_unavailable');
  }else{
   await voice({action:'runtimeSessions',...base,runtimeId:'webmux'});
   const viewer=await voice({action:'runtimeAttach',...base,runtimeId:'webmux',sessionId:config.terminal});
   await voice({action:'poll',portalId:peers.portalId,streamId:viewer.streamId,after:0});
   await voice({action:'detach',portalId:peers.portalId,streamId:viewer.streamId});
   const result=await voice({action:'runtimeMessage',...base,runtimeId:'mac',sessionId:config.own,message:'one owned voice fixture instruction'});
   if(result.receipt.disposition!=='uncertain'||!portal.unresolvedExternalOperation({deviceId:context.ownerId,installation:binding,threadId:scope.threadId}))throw Error('uncertain_admission_not_retained');
  }
 }finally{broker.close();portal.close();}
 process.stdout.write(JSON.stringify({passed:true,recovered:config.recover,voiceMutationVerified:true}));
}catch(error){
 process.stderr.write(/^[A-Za-z0-9_]+$/.test(error?.code??'')?error.code:'common_client_fixture_failed');
 process.exitCode=1;
}`
		for _, recoverOriginal := range []bool{false, true} {
			payload, _ := json.Marshal(map[string]any{"state": state, "recover": recoverOriginal, "terminal": terminalID, "module": input.ClientModule, "origin": bridge.URL, "token": controllerKey, "own": input.OwnAgent, "foreign": input.ForeignAgent, "operation": op})
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			process := exec.CommandContext(ctx, input.NodeBinary, "--input-type=module", "-e", script)
			process.Stdin = bytes.NewReader(payload)
			output, err := process.Output()
			cancel()
			var result struct {
				Passed                bool `json:"passed"`
				Recovered             bool `json:"recovered"`
				VoiceMutationVerified bool `json:"voiceMutationVerified"`
			}
			if err != nil || json.Unmarshal(output, &result) != nil || !result.Passed || !result.VoiceMutationVerified || result.Recovered != recoverOriginal {
				t.Fatal("owned native voice mutation and fresh-process recovery fixture failed")
			}
		}
		if newOperationPosts.Load() != 1 {
			t.Fatal("original receipt recovery republished the native voice message")
		}

	}

	op.Message = "conflicting owned native fixture message"
	changed, _ := json.Marshal(op)
	requireStatus(t, peerOperationRequest(controllerHandler, controllerKey, "POST", peerPath+"/sessions/"+input.OwnAgent+"/messages", peerRevision, string(changed)), 409)
	after := peerOperationRequest(controllerHandler, controllerKey, "GET", peerPath+"/operations/"+op.RequestID, peerRevision, "")
	requireStatus(t, after, 200)
	if strings.Contains(after.Body.String(), input.Token) || strings.Contains(after.Body.String(), "fixture message") {
		t.Fatal("receipt exposed native credential or message body")
	}
	directory, _ = s.serverDirectory()
	directory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
	federationConfig(t, s, directory)
	requireStatus(t, request(h, "POST", ownPath+"/messages", string(encoded), key), 403)
	requireStatus(t, peerOperationRequest(controllerHandler, controllerKey, "GET", peerPath+"/operations/"+op.RequestID, peerRevision, ""), 200)
}
