//go:build unix

package httpapi

import (
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func enableNativeCreates(t *testing.T, f *nativeCodexHTTPFixture) {
	enableNativeCodexMessages(t, f, true)
	inbox, err := os.MkdirTemp("", "webmux-work-inbox-")
	if err != nil {
		t.Fatal(err)
	}
	inbox, err = filepath.EvalSymlinks(inbox)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(inbox) })
	f.profile.WorkInbox = inbox
	f.profile.AllowCreate = true
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	d, _ := f.s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "session.create", "operation.read")
	federationConfig(t, f.s, d)
}
func createBody(t *testing.T, f *nativeCodexHTTPFixture) string {
	var reply struct {
		Runtimes []commonRuntime `json:"runtimes"`
	}
	w := request(f.handler, "GET", "/session-access/v1", "", f.key)
	requireStatus(t, w, 200)
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil {
		t.Fatal("invalid description")
	}
	for _, v := range reply.Runtimes {
		if v.RuntimeID == "codex" {
			if !containsCapability(v.Capabilities, "session.create") {
				t.Fatal("create not advertised")
			}
			raw, _ := json.Marshal(protocol.CreateOperation{RequestID: "create-original", Target: runtimeCreateTarget(v)})
			return string(raw)
		}
	}
	t.Fatal("no codex runtime")
	return ""
}
func createPost(f *nativeCodexHTTPFixture, body string) *httptest.ResponseRecorder {
	return request(f.handler, "POST", "/session-access/v1/runtimes/codex/sessions", body, f.key)
}
func TestCommonCodexCreateDurableExactNativeResultWithoutAutoTask(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCreates(t, f)
	body := createBody(t, f)
	first := createPost(f, body)
	nativeCodexReceipt(t, first, 202, "admitted")
	var reply struct {
		Receipt commonCreateReceipt `json:"receipt"`
	}
	json.Unmarshal(first.Body.Bytes(), &reply)
	if reply.Receipt.ID != "created-independent" || !reply.Receipt.NativeAcknowledged {
		t.Fatal("exact native ID lost")
	}
	cwd := f.createdCwd.Load().(string)
	if !strings.HasPrefix(cwd, f.profile.WorkInbox+string(os.PathSeparator)) {
		t.Fatal("workspace outside app state")
	}
	info, err := os.Lstat(cwd)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("nonprivate workspace")
	}
	nativeCodexReceipt(t, createPost(f, body), 202, "admitted")
	nativeCodexReceipt(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/creations/create-original", "", f.key), 200, "admitted")
	changed := strings.Replace(body, `"host_id":"`, `"host_id":"other-`, 1)
	requireStatus(t, createPost(f, changed), 409)
	starts := 0
	for _, m := range f.methods() {
		if m == "thread/start" {
			starts++
		}
		if m == "thread/queue/add" || m == "thread/queue/start" || m == "thread/resume" {
			t.Fatal("creation sent task or resumed")
		}
	}
	if starts != 1 {
		t.Fatal("creation replayed", starts)
	}
}
func TestCommonCodexLostCreateNeverReplayedOrGuessed(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCreates(t, f)
	body := createBody(t, f)
	f.loseCreateReply.Store(true)
	nativeCodexReceipt(t, createPost(f, body), 202, "uncertain")
	nativeCodexReceipt(t, createPost(f, body), 202, "uncertain")
	nativeCodexReceipt(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/creations/create-original", "", f.key), 200, "uncertain")
	starts := 0
	for _, m := range f.methods() {
		if m == "thread/start" {
			starts++
		}
	}
	if starts != 1 {
		t.Fatal("uncertain original replayed")
	}
}
func TestCommonCodexCreateRequiresScopeOptInAndCurrentExactRuntime(t *testing.T) {
	for _, kind := range []string{"scope", "opt-in", "identity", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			f := newNativeCodexHTTPFixture(t)
			enableNativeCreates(t, f)
			body := createBody(t, f)
			switch kind {
			case "scope":
				d, _ := f.s.serverDirectory()
				d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
				federationConfig(t, f.s, d)
			case "opt-in":
				f.profile.AllowCreate = false
				f.s.store.WriteConfig("codex-runtime.yaml", f.profile)
			case "identity":
				body = strings.Replace(body, `"host_id":"`, `"host_id":"other-`, 1)
			case "symlink":
				link := filepath.Join(t.TempDir(), "work-inbox")
				if err := os.Symlink(f.profile.WorkInbox, link); err != nil {
					t.Fatal(err)
				}
				f.profile.WorkInbox = link
				if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
					t.Fatal(err)
				}
				body = createBody(t, f)
			}
			w := createPost(f, body)
			if kind == "symlink" {
				nativeCodexReceipt(t, w, 202, "rejected")
			} else if w.Code < 400 {
				t.Fatal("invalid create admitted")
			}
			for _, m := range f.methods() {
				if m == "thread/start" {
					t.Fatal("unauthorized/changed create dispatched")
				}
			}
		})
	}
}

func TestPeerCodexCreatePinsRemoteHostAndReadsOriginalWithoutReplay(t *testing.T) {
	for _, mode := range []string{"normal", "post-ack-cut"} {
		t.Run(mode, func(t *testing.T) {
			receiver := newNativeCodexHTTPFixture(t)
			enableNativeCreates(t, receiver)
			endpoint := httptest.NewServer(receiver.handler)
			defer endpoint.Close()
			controller, h := fixture(t, "local")
			federationAccounts(t, controller)
			key := commonTerminalGrant(t, controller)
			gd, _ := receiver.s.serverDirectory()
			base, err := receiver.s.commonTerminalRuntime("owner", gd.Grants[0])
			if err != nil {
				t.Fatal(err)
			}
			d, _ := controller.serverDirectory()
			d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.create", "operation.read")
			d.Grants[0].Runtimes = fixtureSessionSet(t, "codex")
			d.Servers = []serverPeer{{ID: "remote", Name: "Sparky fixture", URL: endpoint.URL, AllowHTTP: true, Credential: receiver.key, SessionOwner: "owner", SessionPrincipal: base.Owner, SessionRuntimes: fixtureSessionSet(t, "codex")}}
			federationConfig(t, controller, d)
			revision := peerSelection(t, h, key, "remote")
			var description struct {
				Runtimes []commonRuntime `json:"runtimes"`
			}
			w := peerOperationRequest(h, key, "GET", "/session-access/v1/peers/remote", revision, "")
			requireStatus(t, w, 200)
			json.Unmarshal(w.Body.Bytes(), &description)
			var target protocol.RuntimeTarget
			for _, v := range description.Runtimes {
				if v.RuntimeID == "codex" {
					target = runtimeCreateTarget(v)
					if !containsCapability(v.Capabilities, "session.create") {
						t.Fatal("peer create capability lost")
					}
				}
			}
			raw, _ := json.Marshal(protocol.CreateOperation{RequestID: "peer-original", Target: target})
			path := "/session-access/v1/peers/remote/runtimes/codex/sessions"
			if mode == "post-ack-cut" {
				receiver.createHook.Store(func() {
					cut := gd
					cut.Grants = append([]serverGrant(nil), gd.Grants...)
					cut.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read")
					federationConfig(t, receiver.s, cut)
				})
			}
			first := peerOperationRequest(h, key, "POST", path, revision, string(raw))
			if mode == "post-ack-cut" {
				result := nativeCodexReceipt(t, first, 202, "uncertain")
				if result["id"] != nil {
					t.Fatal("post-cut native ID leaked through peer")
				}
				federationConfig(t, receiver.s, gd)
				first = peerOperationRequest(h, key, "GET", "/session-access/v1/peers/remote/runtimes/codex/creations/peer-original", revision, "")
				nativeCodexReceipt(t, first, 200, "admitted")
			} else {
				nativeCodexReceipt(t, first, 202, "admitted")
			}

			var created struct {
				Receipt commonCreateReceipt `json:"receipt"`
			}
			json.Unmarshal(first.Body.Bytes(), &created)
			if created.Receipt.RequestID != "peer-original" || created.Receipt.ID != "created-independent" || created.Receipt.Target != target {
				t.Fatal("peer target or ID changed")
			}
			nativeCodexReceipt(t, peerOperationRequest(h, key, "POST", path, revision, string(raw)), 202, "admitted")
			nativeCodexReceipt(t, peerOperationRequest(h, key, "GET", "/session-access/v1/peers/remote/runtimes/codex/creations/peer-original", revision, ""), 200, "admitted")
			count := 0
			for _, m := range receiver.methods() {
				if m == "thread/start" {
					count++
				}
			}
			if count != 1 {
				t.Fatal("peer original replayed", count)
			}
		})
	}
}

func TestIndependentDirectoryCustodyRejectsReplacement(t *testing.T) {
	inbox, err := os.MkdirTemp("", "webmux-inbox-custody-")
	if err != nil {
		t.Fatal(err)
	}
	inbox, err = filepath.EvalSymlinks(inbox)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(inbox)
	cwd, current, err := independentCodexDirectory(inbox, "original")
	if err != nil || current() != nil {
		t.Fatal("allocation failed", err)
	}
	if err = os.Rename(cwd, cwd+".original"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	if current() == nil {
		t.Fatal("replacement directory adopted")
	}
}

func TestCodexCreatePostACKAuthorityCutKeepsOriginalWithoutUnsentClaim(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCreates(t, f)
	body := createBody(t, f)
	d, _ := f.s.serverDirectory()
	originalScopes := d.Grants[0].Scopes
	f.createHook.Store(func() {
		cut := d
		cut.Grants = append([]serverGrant(nil), d.Grants...)
		cut.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read")
		federationConfig(t, f.s, cut)
	})
	response := createPost(f, body)
	receipt := nativeCodexReceipt(t, response, 202, "uncertain")
	if receipt["id"] != nil || receipt["native_acknowledged"] == true {
		t.Fatal("private native ID exposed after cut")
	}
	d.Grants[0].Scopes = originalScopes
	federationConfig(t, f.s, d)
	known := nativeCodexReceipt(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/creations/create-original", "", f.key), 200, "admitted")
	if known["id"] != "created-independent" {
		t.Fatal("native ACK lost from original")
	}
	nativeCodexReceipt(t, createPost(f, body), 202, "admitted")
	starts := 0
	for _, m := range f.methods() {
		if m == "thread/start" {
			starts++
		}
	}
	if starts != 1 {
		t.Fatal("post-ACK original replayed")
	}
}

func TestCodexCreatePrivateCutDoesNotLeakThroughDuplicateOrReceipt(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCreates(t, f)
	body := createBody(t, f)
	f.createHook.Store(func() { f.writeProducer(t, []string{"native-legacy", "created-independent"}) })
	for n := 0; n < 2; n++ {
		r := nativeCodexReceipt(t, createPost(f, body), 202, "uncertain")
		if r["id"] != nil {
			t.Fatal("private creation ID leaked by POST")
		}
	}
	hidden := nativeCodexReceipt(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/creations/create-original", "", f.key), 200, "uncertain")
	if hidden["id"] != nil {
		t.Fatal("private creation ID leaked by readback")
	}
	f.writeProducer(t, []string{"native-legacy"})
	known := nativeCodexReceipt(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/creations/create-original", "", f.key), 200, "admitted")
	if known["id"] != "created-independent" {
		t.Fatal("native original lost")
	}
	count := 0
	for _, m := range f.methods() {
		if m == "thread/start" {
			count++
		}
	}
	if count != 1 {
		t.Fatal("privacy recovery replayed creation")
	}
}
