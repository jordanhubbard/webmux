//go:build darwin || linux

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	bolt "go.etcd.io/bbolt"
)

func retainShortPeerSelection(t *testing.T, src *nativeCodexHTTPFixture, a plane.WorkAssignment, o evaluator.Observation) plane.WorkAssignment {
	t.Helper()
	var b workPlacementBinding
	if err := json.Unmarshal([]byte(o.Binding), &b); err != nil || b.Peer == nil {
		t.Fatal(err)
	}
	parent, proof, err := src.s.peerWorkSourceContext(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	offer := b.Peer.Offer
	offer.Expires = time.Now().Add(150 * time.Millisecond)
	selected, err := src.s.sessionCoord.service.PreparePeerWork(a.Authority, a.Owner, a.ID, b.Peer.Route, offer, parent.input, proof)
	if err != nil {
		t.Fatal(err)
	}
	return selected
}

func TestExpiredPeerSelectionExcludesOldEnvelopeAndSelectsRenewedOffer(t *testing.T) {
	src, dest, a, o := peerPlacementFixture(t)
	selected := retainShortPeerSelection(t, src, a, o)
	time.Sleep(180 * time.Millisecond)
	src.taskGoalStatus.Store("blocked")
	src.statusType.Store("idle")
	reads := dest.reads.Load()
	src.s.maintainPeerWorkReceipts(context.Background())
	requeued, err := src.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || requeued.State != "proposed" || requeued.PeerExecution != nil || len(requeued.ClosedPeerWork) != 1 || requeued.StopEvidence != "" || requeued.Result != "" {
		t.Fatal(requeued, err)
	}
	if dest.reads.Load() != reads || dest.process.inputs.Load() != 0 {
		t.Fatal("cancellation probed worker or used terminal input")
	}
	for _, op := range []string{"admit", "cancel", "status"} {
		code, data := dest.call(peerWorkExchange{Operation: op, Envelope: selected.PeerExecution.Envelope})
		var reply plane.PeerWorkReceipt
		if code != 200 || json.Unmarshal(data, &reply) != nil || reply.State != "cancelled" || !reply.Valid(selected.PeerExecution.Envelope) {
			t.Fatal(op, code, string(data))
		}
	}
	if dest.reads.Load() != reads {
		t.Fatal("late admission probed cancelled worker")
	}
	if obs := src.s.workPlacementObservations(context.Background(), a.Owner, map[string]uint64{}); len(obs) != 0 {
		t.Fatal("old snapshot revived cancelled offer", len(obs))
	}
	engine, err := src.s.evaluatorFor(a.Owner)
	if err != nil {
		t.Fatal(err)
	}
	evidence := ""
	for _, entry := range engine.View().Entries {
		evidence += entry.Text + entry.Input + entry.Receipt
	}
	if !strings.Contains(evidence, "no-admission") || !strings.Contains(evidence, selected.PeerExecution.Envelope.Hash()) || engine.View().Calls != 0 {
		t.Fatal("missing independent exclusion audit or unexpected model call")
	}
	requireStatus(t, dest.callAgent("/availability", map[string]any{"available": true, "seconds": 120}), 200)
	src.taskGoalStatus.Store("active")
	src.statusType.Store("active")
	if err = src.s.maintainSessionCoordination(context.Background()); err != nil {
		t.Fatal(err)
	}
	obs := src.s.workPlacementObservations(context.Background(), a.Owner, map[string]uint64{})
	if len(obs) != 1 {
		t.Fatal("renewed eligible offer not visible", len(obs))
	}
	if _, err = placePeerFixture(t, src, obs[0]); err != nil {
		t.Fatal(err)
	}
	current, err := src.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || current.State != "admitted" || current.PeerExecution == nil || current.PeerExecution.Envelope.Hash() == selected.PeerExecution.Envelope.Hash() || len(current.ClosedPeerWork) != 1 || current.Spec != a.Spec {
		t.Fatal(current, err)
	}
	code, data := dest.call(peerWorkExchange{Operation: "admit", Envelope: selected.PeerExecution.Envelope})
	var reply plane.PeerWorkReceipt
	if code != 200 || json.Unmarshal(data, &reply) != nil || reply.State != "cancelled" {
		t.Fatal("late old request reached replacement", code, string(data))
	}
}

func TestRejectedPeerAdmissionLostCancellationReplyRecoversFromStatus(t *testing.T) {
	src, dest, a, o := peerPlacementFixture(t)
	requireStatus(t, dest.callAgent("/availability", map[string]any{"available": false, "seconds": 120}), 200)
	var admits, cancels atomic.Int64
	var lose atomic.Bool
	lose.Store(true)
	dest.exchangeHook.Store(func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 32769))
		if err != nil {
			t.Error(err)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		var input peerWorkExchange
		if json.Unmarshal(data, &input) != nil {
			t.Error("invalid fixture request")
			return
		}
		if input.Operation == "admit" {
			admits.Add(1)
		}
		if input.Operation != "cancel" {
			next.ServeHTTP(w, r)
			return
		}
		cancels.Add(1)
		recorded := httptest.NewRecorder()
		next.ServeHTTP(recorded, r)
		if recorded.Code == 200 && lose.CompareAndSwap(true, false) {
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = connection.Close()
			return
		}
		for k, values := range recorded.Header() {
			for _, v := range values {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(recorded.Code)
		_, _ = w.Write(recorded.Body.Bytes())
	})
	reads := dest.reads.Load()
	if _, err := placePeerFixture(t, src, o); err == nil {
		t.Fatal("lost cancellation reply claimed success")
	}
	pending, err := src.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || pending.PeerExecution == nil || !pending.PeerExecution.CancelRequested || pending.PeerExecution.CancellationReason != "admission-refused" || pending.PeerExecution.Transport != "uncertain" {
		t.Fatal(pending, err)
	}
	if err = src.s.sessionCoord.service.Close(); err != nil {
		t.Fatal(err)
	}
	src.s.sessionCoord.service = plane.New(src.s.store.Home)
	src.s.sessionCoord.service.Policy = src.s.coordinatorEnabled
	src.taskGoalStatus.Store("blocked")
	src.statusType.Store("idle")
	src.s.maintainPeerWorkReceipts(context.Background())
	src.s.maintainPeerWorkReceipts(context.Background())
	recovered, err := src.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || recovered.State != "proposed" || recovered.PeerExecution != nil || len(recovered.ClosedPeerWork) != 1 || recovered.ClosedPeerWork[0].Receipt.Hash != pending.PeerExecution.Envelope.Hash() {
		t.Fatal(recovered, err)
	}
	if admits.Load() != 1 || cancels.Load() != 1 || dest.reads.Load() != reads {
		t.Fatal("readback resent admission/cancel or probed unavailable worker", admits.Load(), cancels.Load(), dest.reads.Load(), reads)
	}
	inventory, err := dest.f.s.sessionCoord.service.WorkInventory(dest.node, a.Owner, "", "", 100)
	if err != nil || len(inventory.Assignments) != 0 {
		t.Fatal("failed admission executed", inventory, err)
	}
	for _, method := range append(src.methods(), dest.f.methods()...) {
		if method == "turn/start" || method == "thread/goal/set" || method == "thread/resume" || method == "turn/steer" {
			t.Fatal("recovery resumed or steered a goal", method)
		}
	}
}

func TestPeerCancellationGrantWithdrawalHoldsRouteUntilExclusionIsAuthorized(t *testing.T) {
	src, dest, a, o := peerPlacementFixture(t)
	selected := retainShortPeerSelection(t, src, a, o)
	time.Sleep(180 * time.Millisecond)
	grant, err := dest.f.s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for i := range grant.Grants {
		if grant.Grants[i].ID == "work-source" {
			grant.Grants[i].CoordinationWork = false
		}
	}
	federationConfig(t, dest.f.s, grant)
	src.taskGoalStatus.Store("blocked")
	src.statusType.Store("idle")
	reads := dest.reads.Load()
	src.s.maintainPeerWorkReceipts(context.Background())
	held, err := src.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || held.PeerExecution == nil || held.PeerExecution.Envelope != selected.PeerExecution.Envelope || held.PeerExecution.Transport != "authorization-unavailable" || len(held.ClosedPeerWork) != 0 {
		t.Fatal(held, err)
	}
	for i := range grant.Grants {
		if grant.Grants[i].ID == "work-source" {
			grant.Grants[i].CoordinationWork = true
		}
	}
	federationConfig(t, dest.f.s, grant)
	src.s.maintainPeerWorkReceipts(context.Background())
	closed, err := src.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || closed.PeerExecution != nil || len(closed.ClosedPeerWork) != 1 || closed.State != "proposed" {
		t.Fatal(closed, err)
	}
	if dest.reads.Load() != reads || dest.process.inputs.Load() != 0 {
		t.Fatal("recovery reached native worker")
	}
	for _, method := range src.methods() {
		if method == "turn/start" || method == "thread/goal/set" || method == "turn/steer" {
			t.Fatal("exclusion resumed blocked original goal", method)
		}
	}
}

func TestPeerCanExcludeLegacyScopeThatCannotBeDeliveredNatively(t *testing.T) {
	src, dest, a, o := peerPlacementFixture(t)
	selected := retainShortPeerSelection(t, src, a, o)
	peer, credential, ok := src.s.peerWorkConnection(selected)
	if !ok {
		t.Fatal("missing pinned peer")
	}
	e := selected.PeerExecution.Envelope
	e.Spec.Scope = strings.Repeat("<", 8192)
	if !e.Valid() || workScopeDeliverable(e.Spec.Scope) {
		t.Fatal("fixture must be a valid legacy envelope with oversized native encoding")
	}
	before := dest.reads.Load()
	status, err := src.s.fetchPeerWorkReply(context.Background(), peer, credential, "status", e)
	if err != nil || status.State != "absent" {
		t.Fatal(status, err)
	}
	if _, err = src.s.fetchPeerWorkReply(context.Background(), peer, credential, "admit", e); err != errPeerWorkAdmissionRejected {
		t.Fatal("native admission accepted undeliverable scope", err)
	}
	closed, err := src.s.fetchPeerWorkReply(context.Background(), peer, credential, "cancel", e)
	if err != nil || closed.State != "cancelled" || !closed.Valid(e) {
		t.Fatal("legacy scope could not obtain exclusion", closed, err)
	}
	if dest.reads.Load() != before || dest.process.inputs.Load() != 0 {
		t.Fatal("legacy exclusion touched worker")
	}
}

func TestLegacySourceOutboxWithoutExpiryObtainsExclusionWhileParentBlocked(t *testing.T) {
	src, dest, a, o := peerPlacementFixture(t)
	selected := retainShortPeerSelection(t, src, a, o)
	if err := src.s.sessionCoord.service.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := bolt.Open(filepath.Join(src.s.store.Home, "data", "coordination", "state.db"), 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("work_assignments"))
		var old map[string]any
		if err := json.Unmarshal(b.Get([]byte(a.ID)), &old); err != nil {
			return err
		}
		selection := old["peer_execution"].(map[string]any)
		for _, name := range []string{"selected_offer_expires_at", "cancellation_requested", "cancellation_reason"} {
			delete(selection, name)
		}
		raw, err := json.Marshal(old)
		if err != nil {
			return err
		}
		if err = b.Put([]byte(a.ID), raw); err != nil {
			return err
		}
		for _, name := range []string{"work_native_deliveries", "work_no_admission"} {
			if tx.Bucket([]byte(name)).Stats().KeyN != 0 {
				t.Fatal("fixture already has retained effects")
			}
			if err = tx.DeleteBucket([]byte(name)); err != nil {
				return err
			}
		}
		return tx.Bucket([]byte("meta")).Put([]byte("assignment_schema"), []byte("3"))
	})
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	src.s.sessionCoord.service = plane.New(src.s.store.Home)
	src.s.sessionCoord.service.Policy = src.s.coordinatorEnabled
	src.taskGoalStatus.Store("blocked")
	src.statusType.Store("idle")
	reads := dest.reads.Load()
	src.s.maintainPeerWorkReceipts(context.Background())
	current, err := src.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || current.PeerExecution != nil || current.State != "proposed" || len(current.ClosedPeerWork) != 1 || current.ClosedPeerWork[0].Receipt.Hash != selected.PeerExecution.Envelope.Hash() {
		t.Fatal(current, err)
	}
	if dest.reads.Load() != reads || dest.process.inputs.Load() != 0 {
		t.Fatal("legacy recovery probed/started worker")
	}
	engine, err := src.s.evaluatorFor(a.Owner)
	if err != nil {
		t.Fatal(err)
	}
	evidence := ""
	for _, entry := range engine.View().Entries {
		evidence += entry.Receipt
	}
	if !strings.Contains(evidence, "legacy-offer-expiry-unknown") {
		t.Fatal("missing legacy recovery explanation")
	}
}
