//go:build unix

package codexruntime

import (
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"os"
	"testing"
)

func TestNativeReservationContractIsExplicitAndCannotDowngrade(t *testing.T) {
	source := producer(t, "omni-codex", []string{}, []string{})
	uid := uint32(os.Geteuid())
	if _, _, e := loadReservation(source, uid); e != nil {
		t.Fatal(e)
	}
	source.Contract = protocol.MigratedReservationsContract
	if _, _, e := loadReservation(source, uid); e == nil {
		t.Fatal("v2 enrollment accepted downgraded v1 evidence")
	}
	raw, e := json.Marshal(protocol.Reservations{Contract: protocol.MigratedReservationsContract, ApplicationID: "omni-codex", Catalog: "codex", Complete: true, ExcludedSessionIDs: []string{}, PrivateRoots: []string{}, ExcludedPathPrefixes: []string{"/retired/private"}})
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(source.Path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = loadReservation(source, uid); e != nil {
		t.Fatal(e)
	}
	source.Contract = ""
	if _, _, e = loadReservation(source, uid); e == nil {
		t.Fatal("v1 default silently adopted different contract")
	}
	source.Contract = "cooperating-session-reservations/v3"
	if _, _, e = loadReservation(source, uid); e == nil {
		t.Fatal("unknown contract accepted")
	}
}
