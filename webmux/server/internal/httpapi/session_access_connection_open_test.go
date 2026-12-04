package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

type openingProcess struct {
	reader *io.PipeReader
	writer *io.PipeWriter
	done   chan struct{}
	once   sync.Once
}

func newOpeningProcess() *openingProcess {
	r, w := io.Pipe()
	return &openingProcess{reader: r, writer: w, done: make(chan struct{})}
}
func (p *openingProcess) Read(b []byte) (int, error)  { return p.reader.Read(b) }
func (p *openingProcess) Write(b []byte) (int, error) { return len(b), nil }
func (p *openingProcess) Resize(int, int) error       { return nil }
func (p *openingProcess) Wait() terminal.Exit         { <-p.done; return terminal.Exit{} }
func (p *openingProcess) Close() error {
	p.once.Do(func() { _ = p.reader.Close(); _ = p.writer.Close(); close(p.done) })
	return nil
}
func installOpeningBroker(t *testing.T, s *Server, initialize bool) chan terminal.LaunchRequest {
	t.Helper()
	if err := s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	launches := make(chan terminal.LaunchRequest, 20)
	broker, err := session.NewWithLauncher(s.store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(request terminal.LaunchRequest, _ string) (session.Process, error) {
		launches <- request
		return newOpeningProcess(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.sessions = broker
	if initialize {
		if _, err = s.store.InitializeOriginalOperations(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	return launches
}
func enableOpeningGrant(t *testing.T, s *Server) {
	t.Helper()
	directory, err := s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for i := range directory.Grants {
		values := directory.Grants[i].Scopes.values()
		for _, scope := range []string{"connection.list", "connection.open", "operation.read"} {
			if !directory.Grants[i].Scopes.has(scope) {
				values = append(values, scope)
			}
		}
		directory.Grants[i].Scopes = fixtureSessionSet(t, values...)
	}
	federationConfig(t, s, directory)
}
func openingOperation(t *testing.T, h http.Handler, key, path, id string) protocol.ConnectionOpenOperation {
	t.Helper()
	page := commonConnectionTestPage(t, h, key, path)
	op := protocol.ConnectionOpenOperation{RequestID: id, Selection: page.Connections[0].Selection, Credential: protocol.CredentialChoice{Mode: "reference", Selection: &page.Credentials[0].Selection},
		Options: protocol.ConnectionOpenOptions{Terminal: &protocol.TerminalDimensions{Columns: 90, Rows: 30}}}
	return op
}
func operationJSON(t *testing.T, op protocol.ConnectionOpenOperation) string {
	t.Helper()
	raw, err := json.Marshal(op)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func connectionReceipt(t *testing.T, response *httptest.ResponseRecorder, want int) (string, string) {
	t.Helper()
	requireStatus(t, response, want)
	if strings.Contains(response.Body.String(), "password") {
		t.Fatal("private connection data escaped")
	}
	for _, forbidden := range []string{"fixture-private", "private_key_path", "token_env"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatal("private connection data escaped")
		}
	}
	var result struct {
		Receipt struct {
			ID          string                         `json:"id"`
			Disposition string                         `json:"disposition"`
			Context     protocol.ConnectionOpenContext `json:"context"`
		} `json:"receipt"`
	}
	if json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Receipt.Context.Operation != "connection.open" {
		t.Fatal("invalid original receipt")
	}
	return result.Receipt.ID, result.Receipt.Disposition
}
func TestCommonConnectionOpenLocalUsesExactNativeKeyAndNeverRepeatsCreation(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := commonTerminalGrant(t, s)
	enableOpeningGrant(t, s)
	savedCatalogFixture(t, s)
	launches := installOpeningBroker(t, s, true)
	base := "/session-access/v1/runtimes/webmux/connections"
	op := openingOperation(t, h, key, base, "original:local")
	first := request(h, "POST", base+"/ssh-host/open", operationJSON(t, op), key)
	id, disposition := connectionReceipt(t, first, 202)
	if disposition != "admitted" || id == "" {
		t.Fatal("native creation not admitted")
	}
	launch := <-launches
	if launch.SessionID != id || launch.Hostname != "owned.example" || launch.Port != 2222 || launch.Username != "worker" || launch.KeyID != "shared-key" ||
		launch.ResolvedKeyPath == nil || *launch.ResolvedKeyPath != "/do/not/open/fixture-private-key" || launch.Cols != 90 || launch.Rows != 30 {
		t.Fatal("native connection selection changed")
	}
	repeated := request(h, "POST", base+"/ssh-host/open", operationJSON(t, op), key)
	again, disposition := connectionReceipt(t, repeated, 202)
	if again != id || disposition != "admitted" {
		t.Fatal("original native identity changed")
	}
	select {
	case <-launches:
		t.Fatal("native creation repeated")
	default:
	}
	read := request(h, "GET", "/session-access/v1/runtimes/webmux/operations/"+op.RequestID+"?kind=connection.open", "", key)
	original, disposition := connectionReceipt(t, read, 200)
	if original != id || disposition != "admitted" {
		t.Fatal("original readback changed")
	}
	changed := op
	changed.Options.Terminal = &protocol.TerminalDimensions{Columns: 100, Rows: 30}
	requireStatus(t, request(h, "POST", base+"/ssh-host/open", operationJSON(t, changed), key), 409)
	if len(s.sessions.NativeSelections("owner")) != 1 {
		t.Fatal("conflicting operation created another session")
	}
}
func TestCommonConnectionOpenRequiresEnrollmentAndExactFreshOwnedResources(t *testing.T) {
	for _, mode := range []string{"not-enrolled", "expired", "owner", "host", "credential", "unsafe-options", "scope"} {
		t.Run(mode, func(t *testing.T) {
			s, h := fixture(t, "local")
			federationAccounts(t, s)
			key := commonTerminalGrant(t, s)
			enableOpeningGrant(t, s)
			savedCatalogFixture(t, s)
			launches := installOpeningBroker(t, s, mode != "not-enrolled")
			base := "/session-access/v1/runtimes/webmux/connections"
			op := openingOperation(t, h, key, base, "original:denied")
			want := 409
			switch mode {
			case "not-enrolled":
				want = 503
			case "expired":
				op.Selection.ExpiresAtMS = 1
			case "owner":
				op.Selection.Owner.SubjectID = "foreign"
				op.Credential = protocol.CredentialChoice{Mode: "default"}
			case "host":
				op.Selection.HostID = "foreign"
				op.Credential = protocol.CredentialChoice{Mode: "default"}
			case "credential":
				selected := *op.Credential.Selection
				selected.Revision = "changed"
				op.Credential.Selection = &selected
			case "unsafe-options":
				op.Options.Terminal.Columns = 1000
				want = 400
			case "scope":
				directory, _ := s.serverDirectory()
				directory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "connection.list", "operation.read")
				federationConfig(t, s, directory)
				want = 403
			}
			requireStatus(t, request(h, "POST", base+"/ssh-host/open", operationJSON(t, op), key), want)
			select {
			case <-launches:
				t.Fatal("denied selection launched a native process")
			default:
			}
			if len(s.sessions.NativeSelections("owner")) != 0 {
				t.Fatal("denied request created a session")
			}
		})
	}
}
func TestCommonConnectionOpenNativeDefaultsAreExplicitAndDoNotReturnSecrets(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := commonTerminalGrant(t, s)
	enableOpeningGrant(t, s)
	savedCatalogFixture(t, s)
	launches := installOpeningBroker(t, s, true)
	base := "/session-access/v1/runtimes/webmux/connections"
	op := openingOperation(t, h, key, base, "original:defaults")
	op.Credential = protocol.CredentialChoice{Mode: "native-defaults"}
	connectionReceipt(t, request(h, "POST", base+"/ssh-host/open", operationJSON(t, op), key), 202)
	launch := <-launches
	if launch.KeyID != "" || launch.ResolvedKeyPath == nil || *launch.ResolvedKeyPath != "" {
		t.Fatal("explicit native defaults used a different saved key")
	}
}
func TestCommonConnectionOpenReadGrantDoesNotBorrowSessionReadOrWrite(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := commonTerminalGrant(t, s)
	enableOpeningGrant(t, s)
	savedCatalogFixture(t, s)
	_ = installOpeningBroker(t, s, true)
	base := "/session-access/v1/runtimes/webmux/connections"
	op := openingOperation(t, h, key, base, "original:read")
	id, _ := connectionReceipt(t, request(h, "POST", base+"/ssh-host/open", operationJSON(t, op), key), 202)
	directory, _ := s.serverDirectory()
	directory.Grants[0].Scopes = fixtureSessionSet(t, "operation.read")
	federationConfig(t, s, directory)
	original, _ := connectionReceipt(t, request(h, "GET", "/session-access/v1/runtimes/webmux/operations/"+op.RequestID+"?kind=connection.open", "", key), 200)
	if id != original {
		t.Fatal("read-only original result changed")
	}
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/webmux/sessions", "", key), 403)
	requireStatus(t, request(h, "POST", base+"/ssh-host/open", operationJSON(t, op), key), 403)
	directory.Grants[0].Scopes = fixtureSessionSet(t, "session.read")
	federationConfig(t, s, directory)
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/webmux/operations/"+op.RequestID+"?kind=connection.open", "", key), 403)
}
func TestCommonConnectionOpenAdministratorEnrollmentCannotResetLostHistory(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	admin := token(t, s, "owner")
	key := strings.Repeat("owned-open-fixture-", 3)
	body := map[string]any{"owner": "owner", "kind": "session-client", "credential": key, "scopes": []string{"fleet.read", "connection.list", "connection.open", "operation.read"}, "runtimes": []string{"webmux"}, "expires_at": "2099-01-01T00:00:00Z"}
	requireStatus(t, request(h, "PUT", "/api/server-grants/open-client", directoryJSON(body), admin), 204)
	if _, err := s.store.OriginalOperationsIdentity(context.Background()); err != nil {
		t.Fatal("explicit admin enrollment did not initialize original storage", err)
	}
	requireStatus(t, request(h, "PUT", "/api/server-grants/forbidden", directoryJSON(body), key), 401)
	if err := os.Remove(filepath.Join(s.store.Home, "data", "original-operations.yaml")); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, request(h, "PUT", "/api/server-grants/open-client", directoryJSON(body), admin), 409)
	if _, err := os.Stat(filepath.Join(s.store.Home, "data", "original-operations.yaml")); !os.IsNotExist(err) {
		t.Fatal("grant update recreated lost history")
	}
}
