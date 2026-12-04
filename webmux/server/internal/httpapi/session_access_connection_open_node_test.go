package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// This traverses the real controller and receiving peer handlers with the real
// Node consumer. Only native terminal processes are replaced by owned fixtures.
func TestCommonConnectionOpenNodePeerInteropAndLostResponseRecovery(t *testing.T) {
	input := loadCommonOwnedNodeFixture(t)
	first, second := newCommonPeerFixture(t), newCommonPeerFixture(t)
	enableOpeningGrant(t, first.source)
	launches := make([]chan terminal.LaunchRequest, 0)
	for _, f := range []*commonPeerFixture{first, second} {
		enableOpeningGrant(t, f.target.s)
		savedCatalogFixture(t, f.target.s)
		launches = append(launches, installOpeningBroker(t, f.target.s, true))
	}
	directory, _ := first.source.serverDirectory()
	other, _ := second.source.serverDirectory()
	peer := other.Servers[0]
	peer.ID = "second"
	directory.Servers = append(directory.Servers, peer)
	federationConfig(t, first.source, directory)
	var posts atomic.Int32
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			n := posts.Add(1)
			if n == 1 {
				recorder := httptest.NewRecorder()
				first.handler.ServeHTTP(recorder, r)
				if recorder.Code != 202 {
					t.Error("owned native admission did not precede response loss")
				}
				connection, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = connection.Close()
				}
				return
			}
		}
		first.handler.ServeHTTP(w, r)
	}))
	defer bridge.Close()
	payload, _ := json.Marshal(map[string]any{"module": input.Module, "origin": bridge.URL, "token": first.key})
	script := `import assert from 'node:assert/strict';
import {pathToFileURL} from 'node:url';
let raw='';for await(const bytes of process.stdin)raw+=bytes;
const config=JSON.parse(raw);
try {
 const {WebMuxControllerClient}=await import(pathToFileURL(config.module).href);
 const context={ownerId:'phone-fixture',installationBinding:'installation-fixture',authorize(){}};
 const client=new WebMuxControllerClient({origin:config.origin,account:'owner',allowLoopbackHTTP:true,
  credential:()=>({ownerId:context.ownerId,account:'owner',generation:'fixture',token:config.token})});
 const directory=await client.listPeers(context),peers=['remote','second'].map(id=>directory.peers.find(p=>p.id===id));
 const catalogs=await Promise.all(peers.map(p=>client.listRuntimeConnections(p.id,'webmux',context,p.peerSelection)));
 assert.notEqual(catalogs[0].runtime.hostId,catalogs[1].runtime.hostId);
 const receipts=[];
 for(let i=0;i<peers.length;i++){
  const peer=peers[i],catalog=catalogs[i],selected=catalog.connections[0],credential=catalog.credentialRefs[0];
  const operation={requestId:'owned:open:'+i,selection:selected.selection,credential:{mode:'reference',selection:credential.selection},options:{terminal:{columns:90,rows:30}}};
  const result=await client.openRuntimeConnection(peer.id,'webmux',context,peer.peerSelection,operation);
  assert.equal(result.disposition,i===0?'uncertain':'admitted');
  assert.equal(result.executionConfirmed,false);
  const original=await client.readRuntimeConnectionReceipt(peer.id,'webmux',operation.requestId,context,peer.peerSelection);
  assert.equal(original.disposition,'admitted');assert.ok(original.id);assert.deepEqual(original.selection,operation.selection);
  assert.deepEqual(original.credential,operation.credential);
  assert.ok(!JSON.stringify(original).includes('fixture-private'));assert.ok(!JSON.stringify(original).includes(config.token));
  receipts.push(original.id);
 }
 assert.notEqual(receipts[0],receipts[1]);
 process.stdout.write(JSON.stringify({passed:true,peers:2,recovered:true}));
}catch(error){process.stderr.write(/^[A-Za-z0-9_]+$/.test(error?.code??'')?error.code:'common_open_fixture_failed');process.exitCode=1;}`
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
		Passed    bool `json:"passed"`
		Peers     int  `json:"peers"`
		Recovered bool `json:"recovered"`
	}
	if err != nil || json.Unmarshal(output, &result) != nil || !result.Passed || result.Peers != 2 || !result.Recovered {
		if failure, ok := err.(*exec.ExitError); ok {
			t.Logf("bounded fixture code: %.100s", failure.Stderr)
		}
		t.Fatal("owned common connection opening Node/Go peer interoperability failed", err)
	}
	if posts.Load() != 2 {
		t.Fatal("lost outcome replayed a POST")
	}
	for i, launch := range launches {
		select {
		case request := <-launch:
			if request.KeyID != "shared-key" || request.ResolvedKeyPath == nil || request.Cols != 90 || request.Rows != 30 {
				t.Fatal("native credential capture or dimensions changed")
			}
		case <-time.After(time.Second):
			t.Fatal("native launch missing")
		}
		select {
		case <-launch:
			t.Fatal("original lookup replayed a native launch")
		default:
		}
		f := []*commonPeerFixture{first, second}[i]
		if len(f.target.s.sessions.NativeSelections("owner")) != 1 {
			t.Fatal("wrong native terminal count")
		}
	}
}
