//go:build linux

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
)

func TestMigrationDriverReceiverRefusalLeavesOriginalSourceUntouched(t *testing.T) {
	var calls atomic.Int64
	var diagnostic atomic.Bool
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == coordinationMigrationPath {
			calls.Add(1)
			if diagnostic.Load() {
				writeMigrationPrerequisite(w, migrationPrerequisiteError{"private_worker_paths_required"})
				return
			}
			w.WriteHeader(403)
			return
		}
		next.ServeHTTP(w, r)
	})
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_handoff": true}), token(t, p.a, "owner")), 204)
	uid := uint32(os.Geteuid())
	if err := p.a.store.WriteConfig("codex-runtime.yaml", codexRuntimeProfile{Version: 3, ManagedExecutions: true, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: "/private/nonexistent/global.sock", Reservations: []codexReservationProfile{{Path: "/private/nonexistent/privacy.json", ApplicationID: "intake-refusal"}}}); err != nil {
		t.Fatal(err)
	}
	node, _ := p.a.coordinationNode()
	peer := pinnedPeer(t, p.a)
	binding := &plane.Binding{ID: "repository:intake-refusal", Repository: "https://example.test/task.git", Worktree: "/private/original", Branch: "main", Source: "verified-git"}
	if _, err := p.a.sessionCoord.service.PinTaskAuthority(node, "owner", binding.ID, node); err != nil {
		t.Fatal(err)
	}
	ref := plane.Ref{Node: node, Owner: "owner", Session: "codex:original-job", Incarnation: strings.Repeat("a", 32)}
	subject := plane.NativeTaskInput{MemberInput: plane.MemberInput{Ref: ref, Active: true, ExecutionHost: node, Transport: "native-codex", Project: binding}, Runtime: "codex", NativeSession: "original-job", NativeTask: "goal:100", NativeRevision: strings.Repeat("b", 64), NativeIncarnation: strings.Repeat("a", 64)}
	spec := plane.TaskSpec{Key: "original", Scope: "Preserve original goal", Original: ref, ExecutionHost: node, Transport: subject.Transport, Runtime: subject.Runtime, NativeSession: subject.NativeSession, NativeTask: subject.NativeTask, NativeRevision: subject.NativeRevision, NativeIncarnation: subject.NativeIncarnation}
	original, err := p.a.sessionCoord.service.ExecuteNativeTask(node, "owner", subject, plane.TaskCommand{ID: "register-intake-refusal", Action: "register", Project: binding.ID, Spec: &spec})
	if err != nil {
		t.Fatal(err)
	}
	unit := "webmux-work-" + strings.Repeat("c", 32) + ".service"
	// Synthetic ownership is confined to this protocol fixture. The native profile has
	// no live endpoint; a source reattachment before preflight would fail.
	claim := plane.ManagedExecution{Owner: "owner", Thread: subject.NativeSession, ThreadCreated: 100, NativeInstance: subject.NativeIncarnation, Socket: "/private/nonexistent/native.sock", Directory: "/private/original", NativeHome: "/private/nonexistent/home", SupervisorID: strings.Repeat("d", 32), SupervisorDirectory: "/private/nonexistent/supervisor", PID: 999999, StartTicks: "1", BinarySHA256: strings.Repeat("e", 64), Domain: executiondomain.Identity{Unit: unit, Invocation: strings.Repeat("f", 32), Boot: "fixture-only", Group: "/private/" + unit, Device: 1, Inode: 2}}
	if err = p.a.sessionCoord.service.RegisterManagedExecution(claim); err != nil {
		t.Fatal(err)
	}
	policy := handoffresult.Policy{Contract: handoffresult.PolicyContract, Scope: spec.NativeRevision, Seconds: 5, Checks: []handoffresult.Check{{Command: []string{"/usr/bin/true"}, BinarySHA256: strings.Repeat("1", 64)}}}
	settings, err := handoffpolicy.Load(p.a.store, "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, err = handoffpolicy.Update(p.a.store, "owner", settings.Revision, handoffpolicy.Policy{Source: true, Peers: []string{peer.ID}, Validation: []handoffresult.Policy{policy}})
	if err != nil {
		t.Fatal(err)
	}
	route := plane.HandoffSourceRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey}
	plan, err := p.a.sessionCoord.service.ProposeNativeMigration(node, "owner", original.Task.ID, subject, route, policy.Digest(), false, "receiver-refusal-intake")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.a.advanceSourceMigration(context.Background(), "owner", plan.Proposal.ID); err == nil || calls.Load() != 1 {
		t.Fatal("preflight did not precede native attachment", err, calls.Load())
	}
	fresh, err := p.a.sessionCoord.service.MigrationTask(node, "owner", plan.Proposal.ID)
	if err != nil || !reflect.DeepEqual(fresh, original.Task) || fresh.Handoff != nil || fresh.Lease != nil {
		t.Fatal("known receiver refusal changed original work/custody", err)
	}
	diagnostic.Store(true)
	_, err = p.a.advanceSourceMigration(context.Background(), "owner", plan.Proposal.ID)
	var prerequisite migrationPrerequisiteError
	if !errors.As(err, &prerequisite) || prerequisite.code != "private_worker_paths_required" {
		t.Fatal("receiver prerequisite lost", err)
	}
	fresh, err = p.a.sessionCoord.service.MigrationTask(node, "owner", plan.Proposal.ID)
	if err != nil || !reflect.DeepEqual(fresh, original.Task) || fresh.Handoff != nil || fresh.Lease != nil {
		t.Fatal("diagnostic altered source custody", err)
	}
	view, err := p.a.migrationView("owner", plan)
	if err != nil || view.Prerequisite != "private_worker_paths_required" || !strings.Contains(view.Message, "parent permissions") {
		t.Fatal("owner status omitted repair hint", err)
	}
	// A lost proposal reply reuses its retained request without a native probe.
	body := `{"request_id":"receiver-refusal-intake","session_id":"codex:original-job","peer_id":"remote"}`
	requireStatus(t, request(p.ah, "POST", "/api/coordinator/migrations", body, token(t, p.a, "owner")), 200)
	if calls.Load() != 2 {
		t.Fatal("proposal replay retriggered preflight")
	}
}
