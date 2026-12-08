package httpapi

import (
	"context"
	"encoding/json"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
	"strings"
	"testing"
	"time"
)

type migrationHardwareFixture struct{ busy bool }

func (h migrationHardwareFixture) Sample(context.Context, string) hostmetrics.Snapshot {
	now := time.Now().UTC()
	metric := func(v float64) hostmetrics.Metric {
		return hostmetrics.Metric{Value: &v, Source: "migration protocol fixture"}
	}
	cpu := 10.
	if h.busy {
		cpu = 90
	}
	return hostmetrics.Snapshot{Contract: hostmetrics.Contract, OS: "linux", Arch: "amd64", ObservedAt: now, ExpiresAt: now.Add(hostmetrics.MaxAge), CPU: hostmetrics.CPU{Logical: 8, Utilization: metric(cpu), Load1: metric(cpu / 10)}, Memory: hostmetrics.Memory{Total: metric(32 << 30), Available: metric(16 << 30), Pressure: metric(0)}, Swap: hostmetrics.Swap{Total: metric(0), Used: metric(0), In: metric(0), Out: metric(0)}, Disk: hostmetrics.Disk{Scope: "webmux-home", Total: metric(100 << 30), Available: metric(50 << 30)}, GPUStatus: "unknown", GPUs: []hostmetrics.GPU{}}
}
func (h migrationHardwareFixture) Latest() *hostmetrics.Snapshot {
	sample := h.Sample(context.Background(), "")
	return &sample
}
func TestMigrationOpportunityRequiresMeasuredComparableImprovement(t *testing.T) {
	source := (migrationHardwareFixture{busy: true}).Sample(context.Background(), "")
	dest := (migrationHardwareFixture{}).Sample(context.Background(), "")
	now := time.Now()
	if !migrationMayImprove(source, dest, now) {
		t.Fatal("known CPU opportunity omitted")
	}
	for _, change := range []func(*hostmetrics.Snapshot){func(s *hostmetrics.Snapshot) { s.ExpiresAt = now.Add(-time.Second) }, func(s *hostmetrics.Snapshot) { s.CPU.Utilization.Value = nil; s.CPU.Utilization.Reason = "unknown" }, func(s *hostmetrics.Snapshot) { s.Arch = "arm64" }, func(s *hostmetrics.Snapshot) { s.CPU.Logical = 1 }, func(s *hostmetrics.Snapshot) { s.Memory.Available.Value = nil; s.Memory.Available.Reason = "unknown" }} {
		copy := dest
		change(&copy)
		if migrationMayImprove(source, copy, now) {
			t.Fatal("stale, unknown or incomparable capacity authorized migration")
		}
	}
	if migrationMayImprove(dest, dest, now) {
		t.Fatal("idle host generated placement work")
	}
}
func TestMigrationObservationKeepsOriginalScopeAndStableAuditInput(t *testing.T) {
	local := (migrationHardwareFixture{busy: true}).Sample(context.Background(), "")
	dest := (migrationHardwareFixture{}).Sample(context.Background(), "")
	source := coordinatorNativeSource{spec: plane.TaskSpec{Scope: "Original scope and every mandatory validation", NativeSession: "original", NativeIncarnation: strings.Repeat("a", 64)}}
	settings := handoffpolicy.View{Revision: strings.Repeat("b", 64)}
	candidate := migrationPeerCandidate{binding: migrationPlacementBinding{PeerKey: "peer-project", PeerGeneration: 4, Route: plane.HandoffSourceRoute{Peer: "peer", Owner: "owner", Node: strings.Repeat("c", 32), TLSKey: strings.Repeat("d", 64)}}, hardware: dest}
	a := migrationPlacementObservation(source, settings, strings.Repeat("e", 64), local, candidate)
	local.ObservedAt = local.ObservedAt.Add(time.Second)
	candidate.hardware.ExpiresAt = candidate.hardware.ExpiresAt.Add(time.Second)
	b := migrationPlacementObservation(source, settings, strings.Repeat("e", 64), local, candidate)
	if a.ID == "" || a.ID != b.ID || a.Evidence != b.Evidence || a.ActionInput != b.ActionInput || !strings.Contains(a.Evidence, source.spec.Scope) || !strings.Contains(a.ActionInput, "migrate_original") {
		t.Fatal("sampling created new work or lost full scope")
	}
	source.spec.Scope = strings.Repeat("full scope ", 4000)
	if migrationPlacementObservation(source, settings, "", local, candidate).ID != "" {
		t.Fatal("oversized scope was silently truncated")
	}
}
func TestMigrationDispatchRefusesChangedPolicyBeforeNativeEffects(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	settings, e := handoffpolicy.Load(s.store, "owner")
	if e != nil {
		t.Fatal(e)
	}
	policy := handoffpolicy.Policy{Source: true, Automatic: true, Peers: []string{"peer"}, Validation: []handoffresult.Policy{{Contract: handoffresult.PolicyContract, Scope: strings.Repeat("a", 64), Seconds: 5, Checks: []handoffresult.Check{{Command: []string{"/usr/bin/true"}, BinarySHA256: strings.Repeat("b", 64)}}}}}
	settings, e = handoffpolicy.Update(s.store, "owner", settings.Revision, policy)
	if e != nil {
		t.Fatal(e)
	}
	binding := migrationPlacementBinding{Session: "unowned", Policy: settings.Revision, Route: plane.HandoffSourceRoute{Owner: "owner"}}
	raw, _ := json.Marshal(binding)
	o := evaluator.Observation{Kind: "migration-placement", Intervention: "migrate_work", ID: "migration-placement:" + evaluatorDigest(string(raw)), Binding: string(raw)}
	policy.Automatic = false
	if _, e = handoffpolicy.Update(s.store, "owner", settings.Revision, policy); e != nil {
		t.Fatal(e)
	}
	if _, e = s.migrateObservedWork(context.Background(), "owner", o, "fixture-request", func() error { return nil }); e == nil {
		t.Fatal("disabled migration entered native path")
	}
	plans, e := s.sessionCoord.service.MigrationPlans("owner")
	if e != nil || len(plans) != 0 {
		t.Fatal("refusal changed original work", e)
	}
	for _, kind := range []string{"terminal", "codex", "work-placement"} {
		o.Kind = kind
		if _, e = s.migrateObservedWork(context.Background(), "owner", o, "fixture-request", func() error { return nil }); e == nil {
			t.Fatal("ordinary channel invoked migration")
		}
	}
}

func TestMigrationIdleReceiverHardwareRequiresExplicitSourceScope(t *testing.T) {
	hardware := (migrationHardwareFixture{}).Sample(context.Background(), "")
	snapshot := plane.ProjectSnapshot{Contract: plane.Contract, Node: strings.Repeat("a", 32), Owner: "owner", Project: "project", Enabled: true, MigrationReceiver: true, SourceNode: strings.Repeat("b", 32), SourceOwner: "owner", Hardware: &hardware, Members: []plane.Member{}, Claims: []plane.Claim{}, Resources: []plane.ResourceView{}}
	if !snapshot.Valid(snapshot.Node, "owner", "project") {
		t.Fatal("configured empty receiver omitted")
	}
	for _, change := range []func(*plane.ProjectSnapshot){func(s *plane.ProjectSnapshot) { s.MigrationReceiver = false }, func(s *plane.ProjectSnapshot) { s.SourceNode = s.Node }, func(s *plane.ProjectSnapshot) { s.SourceOwner = "" }, func(s *plane.ProjectSnapshot) { s.Enabled = false }} {
		copy := snapshot
		change(&copy)
		if copy.Valid(snapshot.Node, "owner", "project") {
			t.Fatal("unscoped empty hardware accepted")
		}
	}
}
