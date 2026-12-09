//go:build darwin || linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

func TestPeerHandoffImportsOnlyReservedVerifiedCapsule(t *testing.T) {
	var mode atomic.Value
	mode.Store("valid")
	var archive atomic.Value
	var expected atomic.Value
	var calls atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationHandoffPath {
			next.ServeHTTP(w, r)
			return
		}
		calls.Add(1)
		var q handoffSourceRequest
		if r.TLS == nil || json.NewDecoder(r.Body).Decode(&q) != nil || !q.valid() || q.Operation != "capsule" {
			w.WriteHeader(400)
			return
		}
		receipt := expected.Load().(checkpoint.Receipt)
		data := append([]byte(nil), archive.Load().([]byte)...)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("X-WebMux-Checkpoint-SHA256", receipt.SHA256)
		switch mode.Load().(string) {
		case "hash":
			data[len(data)/2] ^= 1
		case "header":
			w.Header().Set("X-WebMux-Checkpoint-SHA256", strings.Repeat("f", 64))
		case "truncated":
			data = data[:len(data)/2]
		case "forbidden":
			w.WriteHeader(403)
			return
		}
		w.Write(data)
	})
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_handoff": true}), token(t, p.a, "owner")), 204)
	peer := pinnedPeer(t, p.a)
	local, _ := p.a.coordinationNode()
	fixture := plane.New(t.TempDir())
	t.Cleanup(func() { fixture.Close() })
	original := reserveRoutingDestination(t, fixture, "capsule-source-thread")
	task := original.Source
	task.Authority = peer.Identity.NodeID
	task.Spec.Original.Node = task.Authority
	task.Custodian = task.Spec.Original
	task.Handoff.Source = task.Spec.Original
	task.Handoff.Destination.Node = local
	work, home, store, destination := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{work, home, store, destination} {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	objective := "Continue the same unfinished task with required validation."
	hash := func(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
	scope, _ := json.Marshal([]any{task.Spec.NativeSession, task.Spec.NativeTask, hash([]byte(objective))})
	task.Spec.NativeRevision = hash(scope)
	budget := int64(1000)
	goal := checkpoint.Goal{Thread: task.Spec.NativeSession, Created: 100, Objective: objective, Status: "paused", Tokens: 22, Seconds: 3, Budget: &budget}
	rollout := "sessions/2026/12/08/rollout-transfer.jsonl"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(home, rollout)), 0700); err != nil {
		t.Fatal(err)
	}
	metadata, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": task.Spec.NativeSession, "cwd": work}})
	if err := os.WriteFile(filepath.Join(home, rollout), append(metadata, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "progress.txt"), []byte("original unfinished progress\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(work)
	if err != nil {
		t.Fatal(err)
	}
	capsule, err := checkpoint.Capture(context.Background(), store, checkpoint.Source{Directory: work, ExpectedDirectory: info, NativeHome: home, Rollout: rollout, Binding: checkpoint.Binding{Task: task.ID, Owner: "owner", SourceNode: task.Authority, Thread: task.Spec.NativeSession, OriginalGoal: task.Spec.NativeTask, CurrentGoal: task.Spec.NativeTask, NativeRevision: task.Spec.NativeRevision, ScopeSHA256: task.Spec.NativeRevision, NativeIncarnation: task.Spec.NativeIncarnation}, Accounting: checkpoint.Accounting{Original: goal, Current: goal}}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(capsule.Path)
	if err != nil {
		t.Fatal(err)
	}
	archive.Store(raw)
	expected.Store(capsule.Receipt)
	task.Handoff.Checkpoint = capsule.Receipt.SHA256
	task.Handoff.GoalAccounting = capsule.Receipt.AccountingSHA256
	launch := original.Launch
	launch.ImportStore = destination
	launch.SourceRoute = plane.HandoffSourceRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey}
	allow := func() error { return nil }
	if _, err = p.a.importHandoffCapsule(context.Background(), "owner", strings.Repeat("e", 64), allow); err == nil || calls.Load() != 0 {
		t.Fatal("unreserved history fetched")
	}
	if _, err = p.a.sessionCoord.service.PinTaskAuthority(local, "owner", task.Project, task.Authority); err != nil {
		t.Fatal(err)
	}
	reservation, err := p.a.sessionCoord.service.ReserveHandoffDestination(local, "owner", task, capsule.Receipt, launch)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"hash", "header", "truncated", "forbidden"} {
		mode.Store(m)
		if _, err = p.a.importHandoffCapsule(context.Background(), "owner", reservation.ID, allow); err == nil {
			t.Fatal("invalid transfer imported", m)
		}
		if _, err = checkpoint.VerifyImported(context.Background(), destination, capsule.Receipt, checkpoint.Limits{}, allow); err == nil {
			t.Fatal("failed transfer published files", m)
		}
	}
	mode.Store("valid")
	imported, err := p.a.importHandoffCapsule(context.Background(), "owner", reservation.ID, allow)
	if err != nil {
		t.Fatal("reserved transfer", err)
	}
	content, err := os.ReadFile(filepath.Join(imported.Workspace, "progress.txt"))
	if err != nil || !bytes.Equal(content, []byte("original unfinished progress\n")) {
		t.Fatal("transfer lost source progress", err)
	}
	replayCalls := calls.Load()
	if _, err = p.a.importHandoffCapsule(context.Background(), "owner", reservation.ID, allow); err != nil || calls.Load() != replayCalls {
		t.Fatal("lost import reply retransferred source archive", err)
	}
	before := calls.Load()
	if _, err = p.a.importHandoffCapsule(context.Background(), "owner", reservation.ID, func() error { return plane.ErrUnauthorized }); err == nil || calls.Load() != before {
		t.Fatal("revoked admission fetched checkpoint")
	}
	if err = os.WriteFile(filepath.Join(imported.Workspace, "progress.txt"), []byte("changed after import"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = p.a.importHandoffCapsule(context.Background(), "owner", reservation.ID, allow); err == nil || calls.Load() != replayCalls {
		t.Fatal("changed workspace overwritten or retransferred", err)
	}
	claims, err := p.a.sessionCoord.service.ManagedExecutions("owner")
	if err != nil || len(claims) != 0 {
		t.Fatal("file transfer admitted execution", err)
	}
}
