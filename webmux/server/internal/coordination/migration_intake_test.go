package coordination

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func migrationIntakeFixture(t *testing.T) (*harness, NativeTaskInput, CoordinatorTask, MigrationPlan) {
	t.Helper()
	h, proof, task := nativeRestartFixture(t)
	m := managedFixture()
	m.Thread = proof.NativeSession
	m.NativeInstance = proof.NativeIncarnation
	m.SupervisorID = strings.Repeat("c", 32)
	m.SupervisorDirectory = "/private/source-supervisor"
	if err := h.s.RegisterManagedExecution(m); err != nil {
		t.Fatal(err)
	}
	route := HandoffSourceRoute{Peer: "receiver", Node: strings.Repeat("b", 32), Owner: "owner", TLSKey: strings.Repeat("f", 64)}
	p, err := h.s.ProposeNativeMigration(testNode, "owner", task.ID, proof, route, strings.Repeat("a", 64), false, "original-migration-request")
	if err != nil {
		t.Fatal(err)
	}
	return h, proof, task, p
}
func TestMigrationIntakeRetainsOriginalProposalWithoutFreezingOrMovingCustody(t *testing.T) {
	h, proof, original, plan := migrationIntakeFixture(t)
	task, err := h.s.MigrationTask(testNode, "owner", plan.Proposal.ID)
	if err != nil || !reflect.DeepEqual(task, original) || task.Handoff != nil {
		t.Fatal("proposal changed source work", err)
	}
	again, err := h.s.ProposeNativeMigration(testNode, "owner", original.ID, proof, plan.Proposal.Route, plan.Proposal.Policy, false, plan.Request)
	if err != nil || !reflect.DeepEqual(again, plan) {
		t.Fatal("lost intake reply", err)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	resumed, err := h.s.MigrationPlan("owner", plan.Proposal.ID)
	if err != nil || !reflect.DeepEqual(resumed, plan) {
		t.Fatal("proposal restart", err)
	}
	if rows, err := h.s.MigrationPlans("foreign"); err != nil || len(rows) != 0 {
		t.Fatal("owner leak", err)
	}
	route := plan.Proposal.Route
	route.TLSKey = strings.Repeat("e", 64)
	if _, err = h.s.ProposeNativeMigration(testNode, "owner", original.ID, proof, route, plan.Proposal.Policy, false, "different-migration-request"); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("proposal rebound without retained intent", err)
	}
	input := handoffInput(original)
	input.ID = plan.Proposal.ID
	input.Destination = plan.Proposal.Destination
	input.DestinationRoute = plan.Proposal.Route
	input.AcceptancePolicy = plan.Proposal.Policy
	began, err := h.s.BeginNativeHandoff(testNode, "owner", proof, input)
	if err != nil {
		t.Fatal(err)
	}
	task, err = h.s.MigrationTask(testNode, "owner", plan.Proposal.ID)
	if err != nil || task.Handoff.ID != began.Task.Handoff.ID || task.Handoff.State != "checkpoint-pending" {
		t.Fatal("proposal lost original handoff", err)
	}
	if err = h.s.RecordMigrationReceiverClosed(testNode, "owner", plan.Proposal.ID); err == nil {
		t.Fatal("unaccepted source retired transport")
	}
}
func TestMigrationAdmissionRequiresPinnedAuthorityAndReconcilesPrivateAllocation(t *testing.T) {
	_, _, _, plan := migrationIntakeFixture(t)
	p := plan.Proposal
	dest := New(t.TempDir())
	defer dest.Close()
	route := HandoffSourceRoute{Peer: "source", Node: p.Source.Node, Owner: p.Owner, TLSKey: strings.Repeat("a", 64)}
	launch := DestinationLaunch{SourceRoute: route, Binary: "/private/codex", BinarySHA256: strings.Repeat("c", 64), AccountHome: "/private/account", NativeHome: "/private/worker/home", RuntimeBase: "/private/run", SupervisorDirectory: "/private/worker/supervisor", ImportStore: "/private/worker/import"}
	configuration := strings.Repeat("1", 64)
	if _, err := dest.ReserveMigrationAdmission(p.Route.Node, p.Owner, p, route, launch, configuration); !errors.Is(err, ErrTaskAuthority) {
		t.Fatal("receiver silently pinned source", err)
	}
	if _, err := dest.PinTaskAuthority(p.Route.Node, p.Owner, p.Project, p.Source.Node); err != nil {
		t.Fatal(err)
	}
	admission, err := dest.ReserveMigrationAdmission(p.Route.Node, p.Owner, p, route, launch, configuration)
	if err != nil || admission.Context != "" {
		t.Fatal("admission", err)
	}
	if rows, err := dest.ManagedExecutions(p.Owner); err != nil || len(rows) != 0 {
		t.Fatal("preflight adopted/started native work", err)
	}
	if rows, err := dest.DestinationHandoffs(p.Owner); err != nil || len(rows) != 0 {
		t.Fatal("preflight supplied stop/custody proof", err)
	}
	prepared, err := dest.RecordMigrationAdmissionContext(p.Route.Node, p.Owner, p.ID, configuration, strings.Repeat("2", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err = dest.Close(); err != nil {
		t.Fatal(err)
	}
	dest = New(dest.home)
	defer dest.Close()
	again, err := dest.ReserveMigrationAdmission(p.Route.Node, p.Owner, p, route, launch, configuration)
	if err != nil || !reflect.DeepEqual(again, prepared) {
		t.Fatal("admission restart", err)
	}
	if _, err = dest.RecordMigrationAdmissionContext(p.Route.Node, p.Owner, p.ID, configuration, strings.Repeat("3", 64)); err == nil {
		t.Fatal("prepared native context replaced")
	}
	launch.NativeHome = "/private/different-native-home"
	if _, err = dest.ReserveMigrationAdmission(p.Route.Node, p.Owner, p, route, launch, configuration); err == nil {
		t.Fatal("receiver-local allocation rebound")
	}
	if _, err = dest.MigrationAdmission("foreign", p.ID); err == nil {
		t.Fatal("foreign admission exposed")
	}
}

func TestMigrationAdmissionRequiresReceiverProjectPolicy(t *testing.T) {
	_, source, _, plan := migrationIntakeFixture(t)
	p := plan.Proposal
	node, owner := p.Route.Node, p.Owner
	dest := New(t.TempDir())
	t.Cleanup(func() { _ = dest.Close() })
	route := HandoffSourceRoute{Peer: "source", Node: p.Source.Node, Owner: owner, TLSKey: strings.Repeat("a", 64)}
	launch := DestinationLaunch{SourceRoute: route, Binary: "/private/codex", BinarySHA256: strings.Repeat("c", 64), AccountHome: "/private/account", NativeHome: "/private/worker/home", RuntimeBase: "/private/run", SupervisorDirectory: "/private/worker/supervisor", ImportStore: "/private/worker/import"}
	config := strings.Repeat("1", 64)
	if _, err := dest.PinTaskAuthority(node, owner, p.Project, p.Source.Node); err != nil {
		t.Fatal(err)
	}
	repository := *source.Project
	repository.Worktree = "/receiver/verified-worktree"
	external := false
	policy := func(gotOwner string, candidate *Binding, _ string) error {
		if gotOwner != owner {
			t.Fatal("wrong receiver account", gotOwner)
		}
		if candidate == nil || external {
			return ErrExternalAuthority
		}
		if *candidate != repository {
			t.Fatal("used a source or unrelated worktree for receiver policy", candidate)
		}
		return nil
	}
	dest.AdmissionGate = policy
	local := MemberInput{Ref: Ref{Node: node, Owner: owner, Session: "receiver-local", Incarnation: strings.Repeat("c", 32)},
		Active: true, Transport: "ssh", ExecutionHost: p.Source.Node, Project: &repository}
	if err := dest.Sync(node, []MemberInput{local}); err != nil {
		t.Fatal(err)
	}
	if _, err := dest.ReserveMigrationAdmission(node, owner, p, route, launch, config); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("peer-side repository evidence satisfied receiver admission", err)
	}
	local.ExecutionHost, local.Transport = node, "local"
	if err := dest.Sync(node, []MemberInput{local}); err != nil {
		t.Fatal(err)
	}
	admitted, err := dest.ReserveMigrationAdmission(node, owner, p, route, launch, config)
	if err != nil {
		t.Fatal("verified receiver repository refused", err)
	}
	if err = dest.Sync(node, nil); err != nil {
		t.Fatal(err)
	}
	if err = dest.Close(); err != nil {
		t.Fatal(err)
	}
	dest = New(dest.home)
	dest.AdmissionGate = policy
	if reopened, err := dest.ReserveMigrationAdmission(node, owner, p, route, launch, config); err != nil || !reflect.DeepEqual(reopened, admitted) {
		t.Fatal("receiver-local policy evidence did not survive reopening", reopened, err)
	}
	external = true
	if _, err = dest.ReserveMigrationAdmission(node, owner, p, route, launch, config); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("retained migration admission bypassed the backend decision", err)
	}
	if previous, err := dest.MigrationAdmission(owner, p.ID); err != nil || !reflect.DeepEqual(previous, admitted) {
		t.Fatal("readback lost existing allocation", previous, err)
	}
}
func TestMigrationProposalRefusesUnmanagedAndCorruptState(t *testing.T) {
	h, proof, task := nativeRestartFixture(t)
	route := HandoffSourceRoute{Peer: "receiver", Node: strings.Repeat("b", 32), Owner: "owner", TLSKey: strings.Repeat("f", 64)}
	if _, err := h.s.ProposeNativeMigration(testNode, "owner", task.ID, proof, route, strings.Repeat("a", 64), false, "unmanaged-migration-request"); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("unmanaged process adopted", err)
	}
	h, _, _, plan := migrationIntakeFixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		b, _ := migrationTable(tx, migrationPlans, false)
		return b.Put([]byte(digest([]byte("owner\n"+plan.Proposal.Task))), []byte(`{"proposal":{}}`))
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.MigrationPlans("owner"); err == nil {
		t.Fatal("corruption treated as empty intake")
	}
}
