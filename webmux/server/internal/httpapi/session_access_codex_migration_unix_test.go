//go:build unix

package httpapi

import (
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"os"
	"testing"
)

func TestCommonCodexMigratedReservationContractSurvivesProfileBoundary(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	f.profile.Reservations[0].Contract = protocol.MigratedReservationsContract
	if e := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); e != nil {
		t.Fatal(e)
	}
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key), 503)
	raw, e := json.Marshal(protocol.Reservations{Contract: protocol.MigratedReservationsContract, ApplicationID: "omni-codex", Catalog: "codex", Complete: true, ExcludedSessionIDs: []string{}, PrivateRoots: []string{}, ExcludedPathPrefixes: []string{"/owned"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(f.producer, raw, 0600); e != nil {
		t.Fatal(e)
	}
	rows, cursor := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	if len(rows) != 0 || cursor != "" {
		t.Fatal("historical private namespace escaped through HTTP catalog")
	}
	f.writeProducer(t, []string{})
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key), 503)
	f.profile.Reservations[0].Contract = "cooperating-session-reservations/v3"
	if e = f.s.store.WriteConfig("codex-runtime.yaml", f.profile); e != nil {
		t.Fatal(e)
	}
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key), 503)
}
