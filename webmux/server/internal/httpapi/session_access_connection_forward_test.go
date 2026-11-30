package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func TestCommonConnectionOpenPeerAliasesUseOneNativeAdmissionAndOriginalReadback(t *testing.T) {
	f := newCommonPeerFixture(t)
	enableOpeningGrant(t, f.source)
	enableOpeningGrant(t, f.target.s)
	savedCatalogFixture(t, f.target.s)
	launches := installOpeningBroker(t, f.target.s, true)
	directory, _ := f.source.serverDirectory()
	alias := directory.Servers[0]
	alias.ID = "alias"
	directory.Servers = append(directory.Servers, alias)
	federationConfig(t, f.source, directory)
	revision := peerSelection(t, f.handler, f.key, "remote")
	base := "/session-access/v1/peers/remote/runtimes/webmux"
	response := commonPeerReadRequest(f.handler, f.key, base+"/connections", revision)
	requireStatus(t, response, 200)
	var page commonConnectionPage
	if json.Unmarshal(response.Body.Bytes(), &page) != nil {
		t.Fatal("missing native catalog")
	}
	op := protocol.ConnectionOpenOperation{RequestID: "peer:one", Selection: page.Connections[0].Selection,
		Credential: protocol.CredentialChoice{Mode: "default"}, Options: protocol.ConnectionOpenOptions{Terminal: &protocol.TerminalDimensions{Columns: 80, Rows: 24}}}
	response = peerOperationRequest(f.handler, f.key, "POST", base+"/connections/ssh-host/open", revision, operationJSON(t, op))
	id, disposition := connectionReceipt(t, response, 202)
	if id == "" || disposition != "admitted" {
		t.Fatal("peer original not admitted")
	}
	if (<-launches).SessionID != id {
		t.Fatal("wrong receiving session")
	}
	otherRevision := peerSelection(t, f.handler, f.key, "alias")
	again, disposition := connectionReceipt(t, peerOperationRequest(f.handler, f.key, "POST", "/session-access/v1/peers/alias/runtimes/webmux/connections/ssh-host/open", otherRevision, operationJSON(t, op)), 202)
	if again != id || disposition != "admitted" {
		t.Fatal("alias repeated original admission")
	}
	read := peerOperationRequest(f.handler, f.key, "GET", base+"/operations/"+op.RequestID+"?kind=connection.open", revision, "")
	original, disposition := connectionReceipt(t, read, 200)
	if original != id || disposition != "admitted" {
		t.Fatal("peer original receipt missing")
	}
	select {
	case <-launches:
		t.Fatal("alias or readback repeated native effect")
	default:
	}
}
func TestCommonConnectionOpenReceivingScopeIsEnforced(t *testing.T) {
	f := newCommonPeerFixture(t)
	enableOpeningGrant(t, f.source)
	enableOpeningGrant(t, f.target.s)
	savedCatalogFixture(t, f.target.s)
	launches := installOpeningBroker(t, f.target.s, true)
	revision := peerSelection(t, f.handler, f.key, "remote")
	base := "/session-access/v1/peers/remote/runtimes/webmux"
	response := commonPeerReadRequest(f.handler, f.key, base+"/connections", revision)
	requireStatus(t, response, 200)
	var page commonConnectionPage
	_ = json.Unmarshal(response.Body.Bytes(), &page)
	op := protocol.ConnectionOpenOperation{RequestID: "peer:denied", Selection: page.Connections[0].Selection, Credential: protocol.CredentialChoice{Mode: "default"}}
	directory, _ := f.target.s.serverDirectory()
	directory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "connection.list", "operation.read")
	federationConfig(t, f.target.s, directory)
	requireStatus(t, peerOperationRequest(f.handler, f.key, "POST", base+"/connections/ssh-host/open", revision, operationJSON(t, op)), 501)
	select {
	case <-launches:
		t.Fatal("receiving scope denial launched native process")
	default:
	}
}

type openingHTTPProvider struct {
	base      *httpRuntimeFixture
	mode      atomic.Value
	posts     atomic.Int32
	mu        sync.Mutex
	receipts  map[string][]byte
	selection protocol.ResourceSelection
}

func installOpeningHTTPProvider(t *testing.T, base *httpRuntimeFixture) *openingHTTPProvider {
	t.Helper()
	f := &openingHTTPProvider{base: base, receipts: map[string][]byte{}}
	f.mode.Store("")
	p := base.profile
	f.selection = protocol.ResourceSelection{Contract: protocol.ResourceContract, AuthorityID: p.AuthorityID, AuthorityEpoch: "native-epoch",
		HostID: p.HostID, RuntimeID: p.RuntimeID, RuntimeIncarnation: "native-open-a", Owner: p.NativeOwner, ResourceKind: "connection", ResourceID: "native:connection",
		ResourceIncarnation: "connection-a", Revision: "native-revision", ExpiresAtMS: time.Now().Add(time.Minute).UnixMilli()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+base.nativeKey || r.Header.Get("Cookie") != "" {
			t.Error("wrong provider authority")
			writeError(w, 401, "fixture")
			return
		}
		runtime := commonRuntime{AuthorityID: p.AuthorityID, HostID: p.HostID, RuntimeID: p.RuntimeID, RuntimeIncarnation: "native-open-a",
			Owner: p.NativeOwner, Kind: "native.connections", DisplayName: "Owned native", Capabilities: []string{"connection.open", "operation.read"}}
		if r.Method == "GET" && r.URL.Path == "/session-access/v1" {
			writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "authenticated_principal": p.NativePrincipal, "runtimes": []commonRuntime{runtime}, "observed_at_ms": time.Now().UnixMilli()})
			return
		}
		if r.Method == "POST" && r.URL.Path == runtimeBasePath(p.RuntimeID)+"/connections/"+f.selection.ResourceID+"/open" {
			raw, _ := io.ReadAll(io.LimitReader(r.Body, protocol.MaxConnectionOpenBytes+1))
			op, err := protocol.DecodeConnectionOpenOperation(raw)
			if err != nil || protocol.MatchResourceSelection(op.Selection, f.selection, time.Now().UnixMilli()) != nil {
				writeError(w, 409, "fixture")
				return
			}
			f.posts.Add(1)
			original := map[string]any{"request_id": op.RequestID, "disposition": "admitted", "id": "native:created", "context": op.ReceiptContext(), "password": "PRIVATE-OPEN-METADATA"}
			f.mu.Lock()
			if prior, ok := f.receipts[op.RequestID]; ok {
				f.mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(202)
				_, _ = w.Write(prior)
				return
			}
			body, _ := json.Marshal(map[string]any{"contract": protocol.Contract, "receipt": original, "private_key_path": "PRIVATE-OPEN-METADATA"})
			f.receipts[op.RequestID] = body
			f.mu.Unlock()
			if f.mode.Load().(string) == "loss" {
				connection, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = connection.Close()
				}
				return
			}
			if f.mode.Load().(string) == "changed-context" {
				original["context"] = map[string]any{"selection": op.Selection, "operation": "connection.open", "credential": op.Credential, "options": op.Options, "secret": "PRIVATE-OPEN-METADATA"}
				writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "receipt": original})
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(202)
			_, _ = w.Write(body)
			return
		}
		prefix := runtimeBasePath(p.RuntimeID) + "/operations/"
		if r.Method == "GET" && strings.HasPrefix(r.URL.Path, prefix) && r.URL.RawQuery == "kind=connection.open" {
			id := strings.TrimPrefix(r.URL.Path, prefix)
			f.mu.Lock()
			body, ok := f.receipts[id]
			f.mu.Unlock()
			if !ok {
				writeError(w, 404, "fixture")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
			return
		}
		writeError(w, 404, "fixture")
	}))
	t.Cleanup(server.Close)
	p.URL = server.URL
	base.profile = p
	if err := base.s.store.WriteConfig("session-access.yaml", sessionRuntimeProfiles{Version: 1, Providers: []sessionRuntimeProfile{p}}); err != nil {
		t.Fatal(err)
	}
	enableOpeningGrant(t, base.s)
	return f
}
func TestCommonConnectionOpenProviderLossAndUntrustedFieldsRetainOriginalWithoutReplay(t *testing.T) {
	for _, mode := range []string{"", "loss", "changed-context"} {
		t.Run(mode, func(t *testing.T) {
			base := newHTTPRuntimeFixture(t)
			provider := installOpeningHTTPProvider(t, base)
			provider.mode.Store(mode)
			op := protocol.ConnectionOpenOperation{RequestID: "provider:one", Selection: provider.selection, Credential: protocol.CredentialChoice{Mode: "native-defaults"}}
			path := "/session-access/v1/runtimes/mac/connections/" + url.PathEscape(op.Selection.ResourceID) + "/open"
			id, disposition := connectionReceipt(t, request(base.handler, "POST", path, operationJSON(t, op), base.key), 202)
			if mode == "" && (id != "native:created" || disposition != "admitted") {
				t.Fatal("provider receipt unavailable")
			}
			if mode != "" && (id != "" || disposition != "uncertain") {
				t.Fatal("lost or malformed receipt became certain")
			}
			response := request(base.handler, "GET", "/session-access/v1/runtimes/mac/operations/"+op.RequestID+"?kind=connection.open", "", base.key)
			original, state := connectionReceipt(t, response, 200)
			if strings.Contains(response.Body.String(), "PRIVATE-OPEN-METADATA") || original != "native:created" || state != "admitted" || provider.posts.Load() != 1 {
				t.Fatal("original readback exposed private data or replayed")
			}
		})
	}
}
