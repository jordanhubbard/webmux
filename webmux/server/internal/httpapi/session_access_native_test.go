package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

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
	directory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message")
	directory.Grants[0].Runtimes = fixtureSessionSet(t, "mac")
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
	controllerDirectory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message")
	controllerDirectory.Grants[0].Runtimes = fixtureSessionSet(t, "mac")
	receiverRuntime, err := s.commonTerminalRuntime("owner", directory.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	controllerDirectory.Servers = []serverPeer{{ID: "receiver", Name: "Owned native receiver", URL: receiver.URL, AllowHTTP: true,
		Credential: key, SessionOwner: "owner", SessionPrincipal: receiverRuntime.Owner, SessionRuntimes: fixtureSessionSet(t, "mac")}}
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
