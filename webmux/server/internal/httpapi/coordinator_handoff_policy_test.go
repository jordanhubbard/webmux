package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
)

func TestMigrationPolicyAdminCASOwnerScopeAndTerminalMode(t *testing.T) {
	s, h := terminalModeFixture(t, nil)
	path := "/api/coordinator/migration-policy"
	requireStatus(t, request(h, "GET", path, "", ""), 401)
	admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	requireStatus(t, request(h, "POST", "/api/auth/register", `{"username":"member","password":"member-password"}`, admin), 201)
	member := responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"member","password":"member-password"}`, ""))
	for _, method := range []string{"GET", "PUT"} {
		requireStatus(t, request(h, method, path, `{}`, member), 403)
	}
	initial := request(h, "GET", path, "", admin)
	requireStatus(t, initial, 200)
	var v handoffPolicyView
	if err := json.Unmarshal(initial.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Source || v.Receive || v.Automatic || v.Path != "config/handoff.yaml" {
		t.Fatal("unsafe default")
	}
	in := handoffpolicy.View{Revision: v.Revision, Policy: handoffpolicy.Policy{Source: true, Receive: true, Automatic: true, Peers: []string{"remote"}, Validation: []handoffresult.Policy{{Contract: handoffresult.PolicyContract, Scope: strings.Repeat("a", 64), Seconds: 60, Checks: []handoffresult.Check{{Command: []string{"/usr/bin/true"}, BinarySHA256: strings.Repeat("b", 64)}}}}}}
	// Explicit validation argv can exceed the evaluator question decoder's 8 KiB
	// limit. This endpoint must honor its own bounded configuration contract.
	in.Validation[0].Checks[0].Command = append(in.Validation[0].Checks[0].Command, strings.Repeat("x", 9000))
	raw, _ := json.Marshal(in)
	saved := request(h, "PUT", path, string(raw), admin)
	requireStatus(t, saved, 200)
	requireStatus(t, request(h, "PUT", path, string(raw), admin), 409)
	requireStatus(t, request(h, "PUT", path, `{"owner":"member"}`, admin), 400)
	requireStatus(t, request(h, "GET", path+"?owner=member", "", admin), 400)
	onDisk, err := handoffpolicy.Load(s.store, "owner")
	if err != nil || !onDisk.Source || !onDisk.Receive || !onDisk.Automatic {
		t.Fatal("not persisted", err)
	}
	foreign, err := handoffpolicy.Load(s.store, "member")
	if err != nil || foreign.Source || foreign.Receive {
		t.Fatal("policy escaped owner", err)
	}
	if s.coordinatorEnabled() {
		t.Fatal("saving policy changed terminal mode")
	}
}
