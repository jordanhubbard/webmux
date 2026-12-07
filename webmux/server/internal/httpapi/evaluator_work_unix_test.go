//go:build unix

package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func TestNativeWorkDeliveryUsesRetainedExactInputAndNeverReplays(t *testing.T) {
	f, a := nativeReportedAssignmentFixture(t, true)
	ctx := context.Background()
	source, err := f.s.nativeSourceForRuntime(ctx, "owner", "codex", "public-one", false)
	if err != nil {
		t.Fatal(err)
	}
	observed := time.Now()
	proof := plane.WorkerContext{Invocation: a.WorkerInvocation, Native: a.Native, Instance: a.WorkerInstance, BrokerRun: 1, ObservedAt: observed, ExpiresAt: observed.Add(10 * time.Second), Local: true, ExecutionHost: a.Authority, Ref: *a.Worker, Project: a.Project, Worktree: a.Worktree, ContextDigest: a.Spec.ContextDigest}
	for attempt := 0; attempt < 2; attempt++ {
		receipt, err := f.s.deliverObservedWorkAssignment(ctx, a, proof, source, nil)
		if err != nil || !strings.Contains(receipt, "delivery=acknowledged") || !strings.Contains(receipt, a.Spec.Scope) {
			t.Fatal(receipt, err)
		}
	}
	sends := 0
	for _, method := range f.methods() {
		if method == "turn/steer" {
			sends++
		}
	}
	if sends != 1 {
		t.Fatal("native work notification replayed", sends)
	}
	retained, err := f.s.sessionCoord.service.WorkAssignment(a.Authority, "owner", a.ID)
	if err != nil || retained.State != "admitted" || retained.DeliveryState != "acknowledged" || !strings.Contains(retained.DeliveryInput, a.Spec.Scope) || retained.StopEvidence != "" {
		t.Fatal("notification claimed execution/completion", retained, err)
	}
	var payload map[string]any
	if json.Unmarshal([]byte(retained.DeliveryInput), &payload) != nil || payload["scope"] != a.Spec.Scope || payload["parent_task_id"] != a.Spec.Parent {
		t.Fatal(payload)
	}
}

func TestNativeWorkDeliveryRefusesChangedIdentityAndTerminalMode(t *testing.T) {
	for _, reason := range []string{"native-goal", "worker-invocation", "source", "terminal"} {
		t.Run(reason, func(t *testing.T) {
			f, a := nativeReportedAssignmentFixture(t, true)
			source, err := f.s.nativeSourceForRuntime(context.Background(), "owner", "codex", "public-one", false)
			if err != nil {
				t.Fatal(err)
			}
			observed := time.Now()
			proof := plane.WorkerContext{Invocation: a.WorkerInvocation, Native: a.Native, Instance: a.WorkerInstance, BrokerRun: 1, ObservedAt: observed, ExpiresAt: observed.Add(10 * time.Second), Local: true, ExecutionHost: a.Authority, Ref: *a.Worker, Project: a.Project, Worktree: a.Worktree, ContextDigest: a.Spec.ContextDigest}
			switch reason {
			case "native-goal":
				n := *proof.Native
				n.Task = "goal:999"
				proof.Native = &n
			case "worker-invocation":
				proof.Invocation = strings.Repeat("b", 32)
			case "source":
				proof.ContextDigest = strings.Repeat("b", 64)
			case "terminal":
				requireStatus(t, request(f.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, token(t, f.s, "owner")), 200)
			}
			if _, err := f.s.deliverObservedWorkAssignment(context.Background(), a, proof, source, nil); err == nil {
				t.Fatal("unbound delivery accepted")
			}
			for _, method := range f.methods() {
				if method == "turn/steer" {
					t.Fatal("refusal sent native input")
				}
			}
		})
	}
}

func TestWorkPlacementTargetsAreBoundAndScopeIsServerAuthored(t *testing.T) {
	f, a := nativeReportedAssignmentFixture(t, true)
	offer := plane.WorkOffer{Worker: *a.Worker, Invocation: a.WorkerInvocation, Revision: a.OfferRevision, ExecutionHost: a.Authority}
	observation := workPlacementObservation(a, offer)
	if !observation.CanSteer || !strings.Contains(observation.Evidence, a.Spec.Scope) {
		t.Fatal(observation)
	}
	for _, reason := range []string{"owner", "binding", "kind"} {
		altered := observation
		owner := "owner"
		switch reason {
		case "owner":
			owner = "foreign"
		case "binding":
			altered.Binding += " "
		case "kind":
			altered.Kind = "terminal"
		}
		if _, err := f.s.placeObservedWork(context.Background(), owner, altered, func() error { return nil }); err == nil {
			t.Fatal("unbound placement accepted", reason)
		}
	}
	text, err := workDeliveryText(a)
	if err != nil || strings.Contains(text, evaluator.Interventions["place_work"]) || !strings.Contains(text, "start-once") || !strings.Contains(text, "historical") {
		t.Fatal(text, err)
	}
}

func TestNativeWorkDeliveryLostAckUsesReadbackWithoutAnotherInput(t *testing.T) {
	f, a := nativeReportedAssignmentFixture(t, true)
	f.loseSteerReply.Store(true)
	send := func() (string, error) {
		source, err := f.s.nativeSourceForRuntime(context.Background(), "owner", "codex", "public-one", false)
		if err != nil {
			return "", err
		}
		observed := time.Now()
		proof := plane.WorkerContext{Invocation: a.WorkerInvocation, Native: a.Native, Instance: a.WorkerInstance, BrokerRun: 1, ObservedAt: observed, ExpiresAt: observed.Add(10 * time.Second), Local: true, ExecutionHost: a.Authority, Ref: *a.Worker, Project: a.Project, Worktree: a.Worktree, ContextDigest: a.Spec.ContextDigest}
		return f.s.deliverObservedWorkAssignment(context.Background(), a, proof, source, nil)
	}
	if _, err := send(); err == nil {
		t.Fatal("lost native ACK became confirmed delivery")
	}
	retained, err := f.s.sessionCoord.service.WorkAssignment(a.Authority, "owner", a.ID)
	if err != nil || retained.DeliveryState != "uncertain" || retained.State != "admitted" {
		t.Fatal(retained, err)
	}
	receipt, err := send()
	if err != nil || !strings.Contains(receipt, "recovered without resend") {
		t.Fatal(receipt, err)
	}
	f.queuedMu.Lock()
	count := len(f.steered)
	f.queuedMu.Unlock()
	if count != 1 {
		t.Fatal("uncertain assignment notification was resent", count)
	}
	retained, err = f.s.sessionCoord.service.WorkAssignment(a.Authority, "owner", a.ID)
	if err != nil || retained.DeliveryState != "acknowledged" || retained.State != "admitted" || retained.StopEvidence != "" {
		t.Fatal(retained, err)
	}
}

func TestOwnerWorkRejectsUndeliverableWireScopeBeforeRetention(t *testing.T) {
	f := nativePermitFixture(t)
	body := nativeWorkRequest()
	body["scope"] = "RAW_SCOPE_SENTINEL"
	raw := strings.ReplaceAll(directoryJSON(body), "RAW_SCOPE_SENTINEL", strings.Repeat("<", 3000))
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/assignments", raw, token(t, f.s, "owner")), 400)
	node, _ := f.s.coordinationNode()
	rows, err := f.s.sessionCoord.service.PendingOwnerWork(node, "owner")
	if err != nil || len(rows) != 0 {
		t.Fatal("undeliverable work was retained", rows, err)
	}
}

func TestWorkSourceProofRejectsForeignNodeOrOwnerBeforeProviderProbe(t *testing.T) {
	f := nativePermitFixture(t)
	node, _ := f.s.coordinationNode()
	before := len(f.methods())
	for _, ref := range []plane.Ref{{Node: "foreign-node", Owner: "owner", Session: "unused"}, {Node: node, Owner: "foreign-owner", Session: "unused"}} {
		if _, _, err := f.s.workSourceProof(context.Background(), "owner", ref, strings.Repeat("a", 32)); err == nil {
			t.Fatal("foreign execution source accepted", ref)
		}
	}
	if len(f.methods()) != before {
		t.Fatal("foreign source caused a native provider probe")
	}
}
