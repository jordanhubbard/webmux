//go:build unix

package httpapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestNativeProjectContextIsFreshPrivateAndDoesNotCreateBrokerMembers(t *testing.T) {
	f := nativePermitFixture(t)
	source, err := f.s.coordinatorNativeSource(context.Background(), "owner", "public-one")
	if err != nil {
		t.Fatal(err)
	}
	project := source.input.Project.ID
	adopted, err := f.s.registerNativeCoordinatorTask("owner", "peer-summary-adopt", "", source)
	if err != nil {
		t.Fatal(err)
	}
	native := f.s.nativeProjectContext(context.Background(), "owner", project)
	if native == nil || !native.Valid() || !native.Fresh(time.Now()) || len(native.Tasks) != 1 || native.Tasks[0].ID != adopted.Task.ID || native.Tasks[0].ScopeKind != "native_task" || !native.Incomplete {
		t.Fatal(native)
	}
	for _, optIn := range []bool{false, true} {
		req := httptest.NewRequest("POST", coordinationSnapshotPath, strings.NewReader(`{"project_id":"`+project+`"}`))
		req.TLS = &tls.ConnectionState{}
		req = req.WithContext(context.WithValue(req.Context(), federationContextKey{}, serverGrant{Coordination: true, Owner: "owner"}))
		if optIn {
			req.Header.Set(coordinationNativeContextHeader, "v1")
		}
		result := httptest.NewRecorder()
		f.s.exportCoordinationSnapshot(result, req, "owner")
		if result.Code != 200 {
			t.Fatal(result.Code, result.Body.String())
		}
		var snapshot plane.ProjectSnapshot
		if err := json.Unmarshal(result.Body.Bytes(), &snapshot); err != nil || !snapshot.Valid(source.node, "owner", project) {
			t.Fatal("invalid native snapshot", err, result.Body.String())
		}
		if optIn && (snapshot.Native == nil || len(snapshot.Native.Tasks) != 1) || !optIn && snapshot.Native != nil {
			t.Fatal("native context negotiation changed", result.Body.String())
		}
	}

	raw, _ := json.Marshal(native)
	for _, private := range []string{"public-one", source.spec.Scope, f.taskCwd.Load().(string), "native_session_id", "lease_id", "input_sha256"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("private scope or control escaped native projection", private)
		}
	}
	if len(f.s.sessions.List("owner")) != 0 {
		t.Fatal("native context fabricated broker membership")
	}
	if foreign := f.s.nativeProjectContext(context.Background(), "other", project); foreign != nil && len(foreign.Tasks) != 0 {
		t.Fatal("cross-owner native context exposed")
	}
	if absent := f.s.nativeProjectContext(context.Background(), "owner", "another-project"); absent == nil || !absent.Incomplete || len(absent.Tasks) != 0 {
		t.Fatal("absence became proof of no work", absent)
	}
	f.taskGoalCreation.Store(999)
	if changed := f.s.nativeProjectContext(context.Background(), "owner", project); changed == nil || len(changed.Tasks) != 0 {
		t.Fatal("changed native task retained fresh context", changed)
	}
	if _, err := f.s.applyOperatingMode("terminal", nil); err != nil {
		t.Fatal(err)
	}
	if f.s.nativeProjectContext(context.Background(), "owner", project) != nil || len(f.s.nativePeerProjects("owner")) != 0 {
		t.Fatal("Terminal mode exported native context")
	}
}

func TestNativePinsSelectPeerProjectsWithoutBrokerMembership(t *testing.T) {
	p := peerPair(t)
	p.mapOwner(t, "owner")
	node, err := p.a.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	project := "native-only-verified-project"
	if _, err = p.a.sessionCoord.service.PinTaskAuthority(node, "owner", project, node); err != nil {
		t.Fatal(err)
	}
	jobs, err := p.a.coordinationPeerJobs(nil)
	if err != nil || len(jobs) != 1 || jobs[0].project != project {
		t.Fatal(jobs, err)
	}
	// A foreign account pin cannot add another project to this mapped owner.
	if _, err = p.a.sessionCoord.service.PinTaskAuthority(node, "other", "foreign-project", node); err != nil {
		t.Fatal(err)
	}
	jobs, err = p.a.coordinationPeerJobs([]plane.MemberInput{})
	if err != nil || len(jobs) != 1 || jobs[0].project != project {
		t.Fatal("foreign project exposed", jobs, err)
	}
	p.mapOwner(t, "")
	jobs, err = p.a.coordinationPeerJobs(nil)
	if err != nil || len(jobs) != 0 {
		t.Fatal("withdrawn owner mapping retained native context", jobs, err)
	}
}
