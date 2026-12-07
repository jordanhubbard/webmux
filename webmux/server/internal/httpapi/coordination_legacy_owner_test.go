package httpapi

import (
	"reflect"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/session"
)

func TestUnownedLegacyTerminalCannotPoisonOwnedCoordination(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	node, err := s.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	legacy := session.Session{ID: "retained-unowned-terminal", Owner: "", Hostname: "localhost", Transport: "local", State: "connected", CreatedAt: "legacy", CoordinationLive: true}
	owned := legacy
	owned.ID, owned.Owner = "owned-terminal", "owner"
	records := []session.Session{legacy, owned}
	inputs := s.coordinationInputs(node, records)
	if len(inputs) != 1 || inputs[0].Ref != coordinationRef(node, owned) || !reflect.DeepEqual(records[0], legacy) {
		t.Fatal("legacy record received inferred ownership or displaced valid owner", records, inputs)
	}
	view, err := s.sessionCoord.service.OwnerView(node, "owner", inputs)
	if err != nil || len(view.Members) != 1 || view.Members[0].Ref != inputs[0].Ref {
		t.Fatal("valid owner view poisoned", view, err)
	}
	if _, err := s.sessionCoord.service.Provision(node, inputs[0]); err != nil {
		t.Fatal("valid session capability refused", err)
	}
}
