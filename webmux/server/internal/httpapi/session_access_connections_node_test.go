package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type commonOwnedNodeFixture struct {
	Owned  bool   `json:"owned_fixture"`
	Node   string `json:"node_binary"`
	SHA    string `json:"node_sha256"`
	Module string `json:"client_module"`
}

func loadCommonOwnedNodeFixture(t *testing.T) commonOwnedNodeFixture {
	t.Helper()
	path := os.Getenv("OMNI_COMMON_CLIENT_FIXTURE_FILE")
	if path == "" {
		t.Skip("requires an explicitly pinned owned Node common-client fixture")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 8192 {
		t.Fatal("owned common-client fixture metadata unavailable")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("owned common-client fixture metadata unreadable")
	}
	var input commonOwnedNodeFixture
	if json.Unmarshal(raw, &input) != nil || !input.Owned || !filepath.IsAbs(input.Node) || !filepath.IsAbs(input.Module) {
		t.Fatal("invalid common-client fixture")
	}
	binary, err := os.ReadFile(input.Node)
	if err != nil {
		t.Fatal("pinned Node unavailable")
	}
	digest := sha256.Sum256(binary)
	if hex.EncodeToString(digest[:]) != input.SHA {
		t.Fatal("pinned Node changed")
	}
	return input
}

// This opt-in contract test uses owned in-process WebMux stores and real Node
// transport/voice consumers. It never opens SSH or contacts a live daemon.
func TestCommonConnectionsNodeConsumerInterop(t *testing.T) {
	input := loadCommonOwnedNodeFixture(t)
	first, second := newCommonPeerFixture(t), newCommonPeerFixture(t)
	for _, f := range []*commonPeerFixture{first, second} {
		enableCommonConnectionRead(t, f.target.s)
		savedCatalogFixture(t, f.target.s)
	}
	enableCommonConnectionRead(t, first.source)
	directory, _ := first.source.serverDirectory()
	other, _ := second.source.serverDirectory()
	peer := other.Servers[0]
	peer.ID = "second"
	directory.Servers = append(directory.Servers, peer)
	federationConfig(t, first.source, directory)
	// Include a general HTTP runtime provider through the original peer.
	installConnectionProvider(t, first.target)
	var writes atomic.Int32
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes.Add(1)
			writeError(w, 405, "read_only_fixture")
			return
		}
		first.handler.ServeHTTP(w, r)
	}))
	defer bridge.Close()
	payload, _ := json.Marshal(map[string]any{"module": input.Module, "origin": bridge.URL, "token": first.key})
	script := `import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
let raw='';for await(const part of process.stdin)raw+=part;
const config=JSON.parse(raw);
try{
 const {WebMuxControllerClient,WebMuxPortal,WebMuxVoiceRequests}=await import(pathToFileURL(config.module).href);
 const context={ownerId:'fixture-phone',installationBinding:'fixture-installation',authorize(){},leaseAuthorize(){}};
 const client=new WebMuxControllerClient({origin:config.origin,account:'owner',allowLoopbackHTTP:true,
  credential:()=>({ownerId:context.ownerId,account:'owner',generation:'fixture',token:config.token})});
 const directory=await client.listPeers(context),peers=['remote','second'].map(id=>directory.peers.find(v=>v.id===id));
 assert.ok(peers.every(v=>v?.enrolled&&v.credentialReady));
 const catalogs=await Promise.all(peers.map(p=>client.listRuntimeConnections(p.id,'webmux',context,p.peerSelection)));
 assert.notEqual(catalogs[0].runtime.hostId,catalogs[1].runtime.hostId);
 for(const catalog of catalogs){
  assert.equal(catalog.connections[0].id,'ssh-host');assert.equal(catalog.credentialRefs[0].id,'shared-key');
  assert.equal(catalog.connections[0].selection.resource_kind,'connection');
  assert.equal(catalog.credentialRefs[0].selection.resource_kind,'credential');
  assert.equal(catalog.connections[0].selection.host_id,catalog.runtime.hostId);
  assert.equal(catalog.connections[0].reachability,'unknown');assert.equal(catalog.credentialRefs[0].availability,'unknown');
  assert.equal(catalog.credentialsExported,false);
  const text=JSON.stringify(catalog);
  assert.ok(!text.includes(config.token)&&!text.includes('fixture-private')&&!text.includes('private_key_path'));
 }
 const native=await client.listRuntimeConnections(peers[0].id,'mac',context,peers[0].peerSelection);
 assert.equal(native.connections[0].selection.resource_kind,'connection');
 assert.equal(native.runtime.kind,'native.connections');
 const portal=new WebMuxPortal({state:'/unused-owned-catalog-fixture',readConfiguration:()=>({
  version:1,enabled:true,origin:config.origin,account:'owner',ownerId:context.ownerId,installationBinding:context.installationBinding,
  generation:'fixture',allowLoopbackHTTP:true,runtimeAccess:{contract:'cooperating-sessions/v1',token:config.token}
 })});
 const broker=new WebMuxVoiceRequests({portal});
 try{
  const scope={deviceId:context.ownerId,callId:'fixture-call',threadId:'fixture-thread',installationBinding:context.installationBinding,instanceId:'fixture'};
  async function voice(input){
   const pending=broker.request(scope,input,{authorize(){},liveAuthorize(){},inputEpoch:1});
   const approval=broker.poll(scope,context.authorize).request;assert.equal(approval.confirmationRequired,false);
   await broker.execute(scope,{requestId:approval.requestId,confirmed:false},context);return pending;
  }
  const list=await voice({action:'peers'});
  for(const id of ['remote','second']){
   const peer=list.peers.find(v=>v.id===id),base={portalId:list.portalId,peerId:id,peerSelection:peer.peerSelection};
   await voice({action:'runtimes',...base});
   const catalog=await voice({action:'runtimeConnections',...base,runtimeId:'webmux'});
   const connection=catalog.connections[0];
   const status=await voice({action:'runtimeConnectionStatus',...base,runtimeId:'webmux',connectionId:connection.id});
   assert.equal(status.connection.selection.resource_incarnation,connection.selection.resource_incarnation);
   assert.equal(status.connection.selection.host_id,connection.selection.host_id);
   assert.equal(status.connection.defaultCredentialId,'shared-key');
  }
 }finally{broker.close();portal.close();}
 process.stdout.write(JSON.stringify({passed:true,peers:2,provider:true,voice:true}));
}catch(error){
 process.stderr.write(/^[A-Za-z0-9_]+$/.test(error?.code??'')?error.code:'common_catalog_fixture_failed');
 process.exitCode=1;
}`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	process := exec.CommandContext(ctx, input.Node, "--input-type=module", "-e", script)
	process.Stdin = bytes.NewReader(payload)
	env := []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "NODE_OPTIONS=") && !strings.HasPrefix(entry, "NODE_PATH=") {
			env = append(env, entry)
		}
	}
	process.Env = env
	output, err := process.Output()
	var result struct {
		Passed   bool `json:"passed"`
		Peers    int  `json:"peers"`
		Provider bool `json:"provider"`
		Voice    bool `json:"voice"`
	}
	if err != nil || json.Unmarshal(output, &result) != nil || !result.Passed || result.Peers != 2 || !result.Provider || !result.Voice {
		t.Fatal("owned common connection Node/Go catalog and voice interoperability failed")
	}
	if writes.Load() != 0 || len(first.target.s.sessions.NativeSelections("owner")) != 0 || len(second.target.s.sessions.NativeSelections("owner")) != 0 {
		t.Fatal("catalog observation attempted a mutation or created a terminal")
	}
}
